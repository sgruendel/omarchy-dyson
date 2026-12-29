package main

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"omarchy-dyson/dyson"
	"omarchy-dyson/keyring"
	"omarchy-dyson/storage"
)

const (
	tickInterval    = 5 * time.Second
	sensorInterval  = time.Minute
	stateInterval   = 5 * time.Minute
	silenceLimit    = 150 * time.Second
	resolveWindow   = 2 * time.Second
	keyringTimeout  = 30 * time.Second
	firstRetryDelay = 5 * time.Second
	maxRetryDelay   = time.Minute
	// A wall clock this far ahead of the ticker means the computer slept.
	sleepGap = 30 * time.Second
)

// Config is device.json, written by the login command. The local password
// stays in the keyring.
type Config struct {
	Serial string `json:"serial"`
	Name   string `json:"name"`
	// FixedHost is the address given to login -host, for networks without mDNS.
	// Addresses found over mDNS are never saved: on another network, a stranger
	// could have the same one and would be sent the local password.
	FixedHost string `json:"fixedHost,omitzero"`
}

// Status is the connection to the purifier, reported in every snapshot.
type Status string

const (
	StatusStarting     Status = "starting"
	StatusSetup        Status = "setup"
	StatusConnecting   Status = "connecting"
	StatusReady        Status = "ready"
	StatusOffline      Status = "offline"
	StatusUnauthorized Status = "unauthorized"
	StatusKeyring      Status = "keyring"
)

// Snapshot leaves readings the purifier has not sent as null.
type Snapshot struct {
	Type           string   `json:"type"`
	Version        int      `json:"version"`
	BackendVersion string   `json:"backendVersion"`
	Status         Status   `json:"status"`
	Name           string   `json:"name"`
	On             bool     `json:"on"`
	Running        bool     `json:"running"`
	Auto           bool     `json:"auto"`
	Night          bool     `json:"night"`
	Speed          *int     `json:"speed"`
	ManualSpeed    int      `json:"manualSpeed"`
	PM25           *int     `json:"pm25"`
	PM10           *int     `json:"pm10"`
	HEPAFilter     *int     `json:"hepaFilter"`
	CarbonFilter   *int     `json:"carbonFilter"`
	Faults         []string `json:"faults"`
}

// errSetup means the login command has not been run yet.
var errSetup = errors.New("no purifier is set up; run the login command")

type attempt struct {
	session  *dyson.Session
	config   Config
	host     string
	modified time.Time
	err      error
}

// App owns the connection. Everything but connecting happens on Run's
// goroutine, so its fields need no locks.
type App struct {
	configPath  string
	historyPath string
	version     string
	log         io.Writer
	port        int
	tick        time.Duration
	password    func(ctx context.Context, serial string) (string, error)
	resolve     func(ctx context.Context, serial string, window time.Duration) (netip.Addr, error)

	session    *dyson.Session
	connecting bool
	config     Config
	modified   time.Time // device.json as of the last attempt
	state      dyson.State
	status     Status
	history    History
	// keepHistoryFile is set if history.json could not be read, so that saving
	// does not replace it. New readings then only last until the backend stops.
	keepHistoryFile bool

	retryDelay time.Duration
	lastHeard  time.Time
	lastSensor time.Time
	lastState  time.Time
}

func newApp(dir string, log io.Writer) (*App, error) {
	version, err := manifestVersion()
	if err != nil {
		return nil, err
	}
	a := &App{
		configPath:  filepath.Join(dir, "device.json"),
		historyPath: filepath.Join(dir, "history.json"),
		version:     version,
		log:         log,
		port:        dyson.Port,
		tick:        tickInterval,
		password:    keyring.Lookup,
		resolve:     dyson.Resolve,
		status:      StatusStarting,
	}
	if err := storage.Load(a.historyPath, &a.history); err != nil {
		a.logf("starting without history and leaving %s as it is: %v", a.historyPath, err)
		a.history = History{}
		a.keepHistoryFile = true
	}
	a.history.prune(time.Now())
	return a, nil
}

func (a *App) logf(format string, args ...any) { fmt.Fprintf(a.log, format+"\n", args...) }

func (a *App) saveHistory() {
	if a.keepHistoryFile {
		return
	}
	if err := storage.Save(a.historyPath, a.history); err != nil {
		a.logf("could not save history: %v", err)
	}
}

func (a *App) snapshot() Snapshot {
	s := Snapshot{
		Type: "snapshot", Version: 1, BackendVersion: a.version,
		Status: a.status, Name: a.config.Name, Faults: []string{},
	}
	if a.status != StatusReady {
		return s
	}
	s.On, s.Running, s.Auto, s.Night = a.state.On(), a.state.Running(), a.state.Auto(), a.state.Night()
	s.Speed, s.ManualSpeed = a.state.Speed(), a.state.ManualSpeed()
	s.PM25, s.PM10 = a.state.PM25(), a.state.PM10()
	s.HEPAFilter, s.CarbonFilter = a.state.HEPAFilter(), a.state.CarbonFilter()
	s.Faults = append(s.Faults, a.state.Faults()...)
	return s
}

func (a *App) configModified() time.Time {
	info, err := os.Stat(a.configPath)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// connect makes one attempt. It runs beside the event loop, so it only reads
// fields that never change after newApp.
func (a *App) connect(ctx context.Context) attempt {
	result := attempt{modified: a.configModified()}
	if err := storage.Load(a.configPath, &result.config); err != nil {
		result.err = fmt.Errorf("%w (%v)", errSetup, err)
		return result
	}
	config := &result.config
	if !dyson.ValidSerial(config.Serial) {
		result.err = errSetup
		return result
	}
	keyringCtx, cancel := context.WithTimeout(ctx, keyringTimeout)
	password, err := a.password(keyringCtx, config.Serial)
	cancel()
	if errors.Is(err, keyring.ErrNotFound) {
		result.err = errSetup
		return result
	}
	if err != nil {
		result.err = errKeyring{err}
		return result
	}
	result.host = config.FixedHost
	if result.host == "" {
		address, err := a.resolve(ctx, config.Serial, resolveWindow)
		if err != nil {
			result.err = err
			return result
		}
		result.host = address.String()
	}
	result.session, result.err = dyson.Dial(ctx, net.JoinHostPort(result.host, strconv.Itoa(a.port)), config.Serial, password)
	return result
}

type errKeyring struct{ error }

func (e errKeyring) Unwrap() error { return e.error }

func statusFor(err error) Status {
	if _, ok := errors.AsType[errKeyring](err); ok {
		return StatusKeyring
	}
	switch {
	case errors.Is(err, errSetup):
		return StatusSetup
	case errors.Is(err, dyson.ErrUnauthorized):
		return StatusUnauthorized
	}
	return StatusOffline
}

// drop forgets the session and what it reported, which may now be outdated.
func (a *App) drop() {
	if a.session != nil {
		a.session.Close()
		a.session = nil
	}
	a.state = dyson.State{}
}

// Run serves commands from in and writes JSON lines to out until EOF or
// cancellation; see docs/protocol.md. It closes in to interrupt a pending read.
func (a *App) Run(ctx context.Context, in io.ReadCloser, out io.Writer) error {
	defer in.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer a.drop()

	encoder := jsontext.NewEncoder(out)
	emit := func(value any) error { return json.MarshalEncode(encoder, value) }
	emitHistory := func() error {
		points := a.history.Points
		if points == nil {
			points = []Point{}
		}
		return emit(struct {
			Type   string  `json:"type"`
			Points []Point `json:"points"`
		}{"history", points})
	}

	attempts := make(chan attempt, 1)
	retry := time.NewTimer(0)
	defer retry.Stop()
	defer func() {
		// Do not leave a connection behind that finished while stopping.
		if a.connecting {
			cancel()
			if last := <-attempts; last.session != nil {
				last.session.Close()
			}
		}
	}()
	begin := func() {
		if a.connecting || a.session != nil {
			return
		}
		a.connecting = true
		retry.Stop()
		go func() { attempts <- a.connect(ctx) }()
	}
	fail := func(status Status, err error) {
		a.logf("%v", err)
		a.drop()
		a.status = status
		a.retryDelay = min(max(a.retryDelay*2, firstRetryDelay), maxRetryDelay)
		// Setup waits for device.json to change instead.
		if status != StatusSetup {
			retry.Reset(a.retryDelay)
		}
	}

	if err := emit(a.snapshot()); err != nil {
		return err
	}
	if err := emitHistory(); err != nil {
		return err
	}
	lines := readLines(ctx, in)
	ticker := time.NewTicker(a.tick)
	defer ticker.Stop()
	lastTick := time.Now().Round(0)

	for {
		var messages <-chan []byte
		var lost <-chan error
		if a.session != nil {
			messages, lost = a.session.Messages(), a.session.Lost()
		}
		select {
		case <-ctx.Done():
			return nil

		case <-retry.C:
			begin()

		case result := <-attempts:
			a.connecting = false
			a.config, a.modified = result.config, result.modified
			if result.err != nil {
				fail(statusFor(result.err), result.err)
			} else {
				if a.history.SwitchTo(a.config.Serial) {
					if err := emitHistory(); err != nil {
						result.session.Close()
						return err
					}
				}
				a.session = result.session
				now := time.Now()
				a.lastHeard, a.lastSensor, a.lastState = now, now, now
				a.status = StatusConnecting // Ready once the state arrives.
			}
			if err := emit(a.snapshot()); err != nil {
				return err
			}

		case payload := <-messages:
			change, closed := a.receive(payload)
			if change == dyson.Nothing {
				continue
			}
			if err := emit(a.snapshot()); err != nil {
				return err
			}
			if closed {
				a.saveHistory()
				if err := emitHistory(); err != nil {
					return err
				}
			}

		case err := <-lost:
			fail(StatusOffline, fmt.Errorf("connection to purifier lost: %w", err))
			if err := emit(a.snapshot()); err != nil {
				return err
			}

		case line, ok := <-lines:
			if !ok {
				return nil
			}
			if line.err != nil {
				return line.err
			}
			id, err := a.execute(ctx, line.data, begin)
			result := map[string]any{"type": "result", "id": id, "ok": err == nil}
			if err != nil {
				a.logf("command failed: %v", err)
				result["error"] = string(codeFor(err))
			}
			if err := emit(result); err != nil {
				return err
			}

		case <-ticker.C:
			// Round(0) drops the monotonic reading, which stops during sleep.
			now := time.Now().Round(0)
			slept := now.Sub(lastTick) > a.tick+sleepGap
			lastTick = now
			if a.connecting {
				continue
			}
			changed := !a.configModified().Equal(a.modified)
			if a.session != nil && changed {
				// The login command may have chosen another purifier.
				a.drop()
				a.status = StatusConnecting
				if err := emit(a.snapshot()); err != nil {
					return err
				}
			}
			if a.session == nil {
				if slept || changed {
					begin()
				}
				continue
			}
			if err := a.poll(ctx, slept); err != nil {
				fail(StatusOffline, err)
				retry.Reset(0)
				if err := emit(a.snapshot()); err != nil {
					return err
				}
			}
		}
	}
}

// receive applies a message and reports whether it completed a history bucket.
func (a *App) receive(payload []byte) (dyson.Change, bool) {
	now := time.Now()
	a.lastHeard = now
	change, err := a.state.Apply(payload)
	if err != nil {
		a.logf("%v", err)
		return dyson.Nothing, false
	}
	if a.state.Known() {
		a.status = StatusReady
		a.retryDelay = 0
	}
	if pm := a.state.PM25(); change == dyson.Sensors && pm != nil {
		return change, a.history.Add(now, *pm, a.state.PM10())
	}
	return change, false
}

// poll asks for what the purifier does not push and notices dead connections.
func (a *App) poll(ctx context.Context, slept bool) error {
	if slept {
		return errors.New("reconnecting after sleep")
	}
	now := time.Now()
	if now.Sub(a.lastHeard) > silenceLimit {
		return errors.New("the purifier stopped answering")
	}
	if now.Sub(a.lastSensor) >= sensorInterval {
		a.lastSensor = now
		if err := a.session.Request(ctx, dyson.RequestSensors); err != nil {
			return err
		}
	}
	if now.Sub(a.lastState) >= stateInterval {
		a.lastState = now
		for _, request := range []dyson.Request{dyson.RequestState, dyson.RequestFaults} {
			if err := a.session.Request(ctx, request); err != nil {
				return err
			}
		}
	}
	return nil
}

type inputLine struct {
	data []byte
	err  error
}

func readLines(ctx context.Context, in io.Reader) <-chan inputLine {
	lines := make(chan inputLine, 16)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 1024), 16<<10)
		for scanner.Scan() {
			select {
			case lines <- inputLine{data: slices.Clone(scanner.Bytes())}:
			case <-ctx.Done():
				return
			}
		}
		if err := scanner.Err(); err != nil {
			select {
			case lines <- inputLine{err: err}:
			case <-ctx.Done():
			}
		}
	}()
	return lines
}
