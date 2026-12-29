package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"strings"
	"testing"
	"time"

	"omarchy-dyson/cloud"
	"omarchy-dyson/dyson/dysontest"
	"omarchy-dyson/keyring"
	"omarchy-dyson/storage"
)

type message struct {
	Snapshot
	ID     string  `json:"id"`
	OK     bool    `json:"ok"`
	Error  string  `json:"error"`
	Points []Point `json:"points"`
}

// harness runs the backend against a fake purifier, as the widget would.
type harness struct {
	t        *testing.T
	in       *io.PipeWriter
	messages chan message
}

func testApp(t *testing.T, purifier *dysontest.Purifier) *App {
	t.Helper()
	a, err := newApp(t.TempDir(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	a.port = purifier.Port()
	a.password = func(context.Context, string) (string, error) { return dysontest.Password, nil }
	a.resolve = func(context.Context, string, time.Duration) (netip.Addr, error) {
		return netip.MustParseAddr("127.0.0.1"), nil
	}
	return a
}

func configure(t *testing.T, a *App) {
	t.Helper()
	if err := storage.Save(a.configPath, Config{Serial: dysontest.Serial, Name: "Office"}); err != nil {
		t.Fatal(err)
	}
}

func start(t *testing.T, a *App) *harness {
	t.Helper()
	inRead, inWrite := io.Pipe()
	outRead, outWrite := io.Pipe()
	h := &harness{t: t, in: inWrite, messages: make(chan message, 100)}
	finished := make(chan error, 1)
	go func() { finished <- a.Run(t.Context(), inRead, outWrite); _ = outWrite.Close() }()
	go func() {
		scanner := bufio.NewScanner(outRead)
		for scanner.Scan() {
			var m message
			if err := json.Unmarshal(scanner.Bytes(), &m); err != nil {
				t.Errorf("bad output %q: %v", scanner.Text(), err)
			}
			h.messages <- m
		}
	}()
	t.Cleanup(func() {
		_ = inWrite.Close()
		select {
		case err := <-finished:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Run did not stop at EOF")
		}
	})
	return h
}

func (h *harness) await(what string, match func(message) bool) message {
	h.t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		select {
		case m := <-h.messages:
			if match(m) {
				return m
			}
		case <-deadline:
			h.t.Fatalf("never saw %s", what)
		}
	}
}

func (h *harness) send(line string) {
	h.t.Helper()
	if _, err := fmt.Fprintln(h.in, line); err != nil {
		h.t.Fatal(err)
	}
}

func TestRunReportsAndControls(t *testing.T) {
	a := testApp(t, dysontest.Start(t))
	configure(t, a)
	h := start(t, a)
	first := h.await("readings", func(m message) bool { return m.Status == StatusReady && m.PM25 != nil })
	if first.Name != "Office" || !first.Auto || first.Speed != nil || *first.PM25 != 7 || *first.HEPAFilter != 98 {
		t.Fatalf("snapshot = %+v", first.Snapshot)
	}
	h.send(`{"id":"1","op":"setSpeed","speed":6}`)
	h.await("speed 6", func(m message) bool { return m.Speed != nil && *m.Speed == 6 && !m.Auto })
	h.send(`{"id":"2","op":"setAuto","on":true}`)
	h.await("auto", func(m message) bool { return m.Auto && m.ManualSpeed == 6 })
	h.send(`{"id":"3","op":"setAuto","on":false}`)
	h.await("the previous speed", func(m message) bool { return m.Speed != nil && *m.Speed == 6 })
	h.send(`{"id":"4","op":"setNight","on":true}`)
	h.await("night mode", func(m message) bool { return m.Night })
	h.send(`{"id":"5","op":"setPower","on":false}`)
	h.await("power off", func(m message) bool { return m.Status == StatusReady && !m.On && !m.Running })

	for id, line := range map[string]string{
		"6": `{"id":"6","op":"setSpeed","speed":11}`,
		"7": `{"id":"7","op":"setSpeed"}`,
		"8": `{"id":"8","op":"setPower"}`,
		"9": `{"id":"9","op":"explode","on":true}`,
		"":  `{"op":`,
	} {
		h.send(line)
		m := h.await("result "+id, func(m message) bool { return m.Type == "result" && m.ID == id })
		if m.OK || m.Error != string(CodeInvalid) {
			t.Errorf("%s: %+v", line, m)
		}
	}
}

func TestRunWaitsForSetup(t *testing.T) {
	a := testApp(t, dysontest.Start(t))
	h := start(t, a)
	h.await("setup", func(m message) bool { return m.Status == StatusSetup })
	h.send(`{"id":"1","op":"setPower","on":true}`)
	if m := h.await("result", func(m message) bool { return m.Type == "result" }); m.Error != string(CodeOffline) {
		t.Fatalf("result = %+v", m)
	}
	configure(t, a) // What the login command does; the next tick notices it.
	h.await("ready", func(m message) bool { return m.Status == StatusReady })
}

func TestRunFollowsNewLogin(t *testing.T) {
	a := testApp(t, dysontest.Start(t))
	configure(t, a)
	a.history = History{Serial: "XXX-EU-OTHER", Points: []Point{{Time: time.Now().UnixMilli(), PM25: 5}}}
	h := start(t, a)
	h.await("the other purifier's history to go", func(m message) bool { return m.Type == "history" && len(m.Points) == 0 })
	h.await("ready", func(m message) bool { return m.Status == StatusReady })
	if err := storage.Save(a.configPath, Config{Serial: dysontest.Serial, Name: "Bedroom"}); err != nil {
		t.Fatal(err)
	}
	h.await("connecting", func(m message) bool { return m.Status == StatusConnecting })
	h.await("the new login", func(m message) bool { return m.Status == StatusReady && m.Name == "Bedroom" })
}

func TestRunReconnects(t *testing.T) {
	purifier := dysontest.Start(t)
	a := testApp(t, purifier)
	configure(t, a)
	h := start(t, a)
	h.await("ready", func(m message) bool { return m.Status == StatusReady })
	purifier.Disconnect()
	h.await("offline", func(m message) bool { return m.Status == StatusOffline && m.PM25 == nil })
	h.send(`{"id":"1","op":"refresh"}`)
	h.await("ready again", func(m message) bool { return m.Status == StatusReady })
	if purifier.Logins() != 2 {
		t.Fatalf("logins = %d", purifier.Logins())
	}
}

func TestRunExplainsFailures(t *testing.T) {
	for name, test := range map[string]struct {
		password string
		err      error
		want     Status
	}{
		"outdated password": {password: "old", want: StatusUnauthorized},
		"empty keyring":     {err: keyring.ErrNotFound, want: StatusSetup},
		"broken keyring":    {err: errors.New("no daemon"), want: StatusKeyring},
	} {
		t.Run(name, func(t *testing.T) {
			a := testApp(t, dysontest.Start(t))
			configure(t, a)
			a.password = func(context.Context, string) (string, error) { return test.password, test.err }
			start(t, a).await(string(test.want), func(m message) bool { return m.Status == test.want })
		})
	}
}

func TestPrintStatusUsesFixedAddress(t *testing.T) {
	a := testApp(t, dysontest.Start(t))
	a.resolve = func(context.Context, string, time.Duration) (netip.Addr, error) {
		t.Error("mDNS asked despite a fixed address")
		return netip.Addr{}, errors.New("no mDNS")
	}
	if err := storage.Save(a.configPath, Config{Serial: dysontest.Serial, Name: "Office", FixedHost: "127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := printStatus(t.Context(), a, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"Office" at 127.0.0.1`, "Speed    auto", "PM2.5    7 µg/m³", "HEPA 98%"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}

// Another device may have the purifier's old address on another network.
func TestPasswordIsNotSentToRememberedAddress(t *testing.T) {
	purifier := dysontest.Start(t)
	a := testApp(t, purifier)
	// Early versions saved the last address as "host".
	old := map[string]string{"serial": dysontest.Serial, "name": "Office", "host": "127.0.0.1"}
	if err := storage.Save(a.configPath, old); err != nil {
		t.Fatal(err)
	}
	if err := printStatus(t.Context(), a, io.Discard); err != nil {
		t.Fatal(err)
	}
	var saved map[string]string
	if err := storage.Load(a.configPath, &saved); err != nil || !maps.Equal(saved, old) {
		t.Fatalf("status changed device.json: %v, %v", saved, err)
	}
	a.resolve = func(context.Context, string, time.Duration) (netip.Addr, error) {
		return netip.Addr{}, errors.New("no mDNS")
	}
	if err := printStatus(t.Context(), a, io.Discard); err == nil || purifier.Logins() != 1 {
		t.Fatalf("err = %v, logins = %d", err, purifier.Logins())
	}
}

func TestHistoryBelongsToOnePurifier(t *testing.T) {
	h := History{Points: []Point{{Time: 1, PM25: 2}}}
	if h.SwitchTo("A") || len(h.Points) != 1 {
		t.Fatal("history from before serials were saved was dropped")
	}
	if h.SwitchTo("A") || len(h.Points) != 1 {
		t.Fatal("reconnecting dropped the history")
	}
	h.Add(time.Now(), 50, nil)
	if !h.SwitchTo("B") || len(h.Points) != 0 || h.pm25.count != 0 || h.Serial != "B" {
		t.Fatalf("history mixes purifiers: %+v", h)
	}
}

func TestHistoryAveragesBuckets(t *testing.T) {
	var h History
	start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	for i, value := range []int{4, 6} {
		if h.Add(start.Add(time.Duration(i)*time.Minute), value, new(value*2)) {
			t.Fatal("bucket closed early")
		}
	}
	// The second bucket has no PM10 reading.
	if !h.Add(start.Add(historyBucket), 10, nil) || !h.Add(start.Add(2*historyBucket), 1, new(1)) {
		t.Fatal("bucket not closed")
	}
	got, err := json.Marshal(h)
	want := fmt.Sprintf(`{"points":[{"t":%d,"v":5,"pm10":10},{"t":%d,"v":10}]}`,
		start.UnixMilli(), start.Add(historyBucket).UnixMilli())
	if err != nil || string(got) != want {
		t.Fatalf("history = %s, %v; want %s", got, err, want)
	}
	h.Add(start.Add(historySpan+2*historyBucket), 1, nil)
	if len(h.Points) != 0 && h.Points[0].Time == start.UnixMilli() {
		t.Fatalf("old point kept: %v", h.Points)
	}
}

func TestChoose(t *testing.T) {
	hj10 := cloud.Device{Serial: "A-1", Name: "One", ProductType: "897", LocalCredentials: "x"}
	other := cloud.Device{Serial: "B-1", ProductType: "438", LocalCredentials: "x"}
	second := hj10
	second.Serial = "A-2"
	choice := func(answer string, devices ...cloud.Device) (cloud.Device, error) {
		return choose(bufio.NewReader(strings.NewReader(answer)), io.Discard, devices)
	}
	if d, err := choice("", other, hj10); err != nil || d != hj10 {
		t.Fatalf("single = %v, %v", d, err)
	}
	if d, err := choice("2\n", hj10, second); err != nil || d != second {
		t.Fatalf("second = %v, %v", d, err)
	}
	if _, err := choice("3\n", hj10, second); err == nil {
		t.Fatal("bad choice accepted")
	}
	if _, err := choice("", other); err == nil {
		t.Fatal("unsupported product accepted")
	}
}

func TestLocaleCountry(t *testing.T) {
	for want, locales := range map[string][]string{"DE": {"", "de_DE.UTF-8"}, "AT": {"de_AT", "en_US"}, "US": {"C", ""}} {
		if got := localeCountry(locales...); got != want {
			t.Errorf("localeCountry(%v) = %s", locales, got)
		}
	}
}
