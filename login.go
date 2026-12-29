package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"omarchy-dyson/cloud"
	"omarchy-dyson/dyson"
	"omarchy-dyson/keyring"
	"omarchy-dyson/storage"
)

var countryPattern = regexp.MustCompile(`^[A-Z]{2}$`)

// login fetches the local password from MyDyson once and stores it in the
// keyring. The account password and token are never written anywhere.
func login(ctx context.Context, a *App, host string) error {
	if host != "" {
		if _, err := netip.ParseAddr(host); err != nil {
			return errors.New("-host must be an IP address")
		}
	}
	terminal := int(os.Stdin.Fd())
	if !term.IsTerminal(terminal) {
		return errors.New("login asks for your MyDyson password, so run it in a terminal")
	}
	fmt.Println("Sign in to MyDyson once to read the purifier's local password.")
	fmt.Println("Your MyDyson password is sent to Dyson only and is not saved.")
	fmt.Println()
	in := bufio.NewReader(os.Stdin)
	email, err := ask(in, "MyDyson email: ")
	if err != nil {
		return err
	}
	country := localeCountry(os.Getenv("LC_ALL"), os.Getenv("LANG"))
	answer, err := ask(in, fmt.Sprintf("Account country [%s]: ", country))
	if err != nil {
		return err
	}
	if answer != "" {
		country = strings.ToUpper(answer)
	}
	if email == "" || !countryPattern.MatchString(country) {
		return errors.New("an email address and a two-letter country code are needed")
	}
	password, err := askHidden(terminal, "MyDyson password (hidden): ")
	if err != nil {
		return err
	}

	account := cloud.New(country)
	challenge, err := account.RequestCode(ctx, email)
	if err != nil {
		return err
	}
	code, err := ask(in, "Code from the email Dyson just sent: ")
	if err != nil {
		return err
	}
	if err := account.Login(ctx, email, string(password), challenge, code); err != nil {
		return err
	}
	devices, err := account.Devices(ctx)
	if err != nil {
		return err
	}
	device, err := choose(in, os.Stdout, devices)
	if err != nil {
		return err
	}
	local, err := device.LocalPassword()
	if err != nil {
		return err
	}
	storeCtx, cancel := context.WithTimeout(ctx, keyringTimeout)
	defer cancel()
	if err := keyring.Store(storeCtx, device.Serial, local); err != nil {
		return err
	}
	if err := storage.Save(a.configPath, Config{Serial: device.Serial, Name: device.Name, FixedHost: host}); err != nil {
		return err
	}
	fmt.Println("\nSaved the local password in the keyring. Testing the connection…")
	return printStatus(ctx, a, os.Stdout)
}

func ask(in *bufio.Reader, prompt string) (string, error) {
	fmt.Print(prompt)
	line, err := in.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// askHidden turns the terminal's echo back on when Ctrl-C ends the prompt.
func askHidden(terminal int, prompt string) ([]byte, error) {
	state, err := term.GetState(terminal)
	if err != nil {
		return nil, err
	}
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupted)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-interrupted:
			_ = term.Restore(terminal, state)
			fmt.Println()
			os.Exit(130)
		case <-done:
		}
	}()
	fmt.Print(prompt)
	defer fmt.Println()
	return term.ReadPassword(terminal)
}

// localeCountry reads DE from de_DE.UTF-8.
func localeCountry(locales ...string) string {
	for _, locale := range locales {
		if _, rest, ok := strings.Cut(locale, "_"); ok && len(rest) >= 2 && countryPattern.MatchString(rest[:2]) {
			return rest[:2]
		}
	}
	return "US"
}

// choose picks the HJ10 and only asks when the account has several.
func choose(in *bufio.Reader, out io.Writer, devices []cloud.Device) (cloud.Device, error) {
	var supported []cloud.Device
	for _, d := range devices {
		if d.ProductType == dyson.ProductType && dyson.ValidSerial(d.Serial) && d.LocalCredentials != "" {
			supported = append(supported, d)
		}
	}
	switch len(supported) {
	case 0:
		return cloud.Device{}, fmt.Errorf("none of the %d products on this account is an HJ10 with local access", len(devices))
	case 1:
		return supported[0], nil
	}
	for i, d := range supported {
		fmt.Fprintf(out, "%d) %q (%s)\n", i+1, d.Name, d.Serial)
	}
	answer, err := ask(in, "Which purifier? ")
	if err != nil {
		return cloud.Device{}, err
	}
	for i, d := range supported {
		if answer == fmt.Sprint(i+1) {
			return d, nil
		}
	}
	return cloud.Device{}, errors.New("no such purifier")
}

// printStatus connects once, read-only, and shows what the purifier reports.
func printStatus(ctx context.Context, a *App, out io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result := a.connect(ctx)
	if result.err != nil {
		return result.err
	}
	defer result.session.Close()
	var state dyson.State
	for !state.Known() || state.PM25() == nil {
		select {
		case payload := <-result.session.Messages():
			if _, err := state.Apply(payload); err != nil {
				return err
			}
		case err := <-result.session.Lost():
			return err
		case <-ctx.Done():
			if !state.Known() {
				return errors.New("connected, but the purifier reported nothing")
			}
			// The sensor can be off; the rest is still worth showing.
			return writeStatus(out, result, &state)
		}
	}
	return writeStatus(out, result, &state)
}

func writeStatus(out io.Writer, connected attempt, state *dyson.State) error {
	value := func(n *int, unit string) string {
		if n == nil {
			return "–"
		}
		return fmt.Sprintf("%d%s", *n, unit)
	}
	speed := value(state.Speed(), "")
	if state.Auto() {
		speed = "auto"
	}
	_, err := fmt.Fprintf(out, "%q at %s\n  Power    %s\n  Speed    %s\n  Night    %s\n  PM2.5    %s\n  PM10     %s\n  Filters  HEPA %s, carbon %s\n",
		connected.config.Name, connected.host, onOff(state.On()), speed, onOff(state.Night()),
		value(state.PM25(), " µg/m³"), value(state.PM10(), " µg/m³"),
		value(state.HEPAFilter(), "%"), value(state.CarbonFilter(), "%"))
	return err
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}
