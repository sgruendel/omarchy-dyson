package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"omarchy-dyson/dyson"
)

// Op names a command sent by the widget; see docs/protocol.md.
type Op string

const (
	OpRefresh  Op = "refresh"
	OpSetPower Op = "setPower"
	OpSetSpeed Op = "setSpeed"
	OpSetAuto  Op = "setAuto"
	OpSetNight Op = "setNight"
)

type Command struct {
	ID    string `json:"id"`
	Op    Op     `json:"op"`
	On    *bool  `json:"on"`
	Speed *int   `json:"speed"`
}

// ErrorCode is what the widget translates into the user's language.
type ErrorCode string

const (
	CodeInvalid ErrorCode = "invalid"
	CodeOffline ErrorCode = "offline"
	CodeFailed  ErrorCode = "failed"
)

var (
	errInvalid = errors.New("invalid command")
	errOffline = errors.New("the purifier is not connected")
)

func codeFor(err error) ErrorCode {
	switch {
	case errors.Is(err, errInvalid):
		return CodeInvalid
	case errors.Is(err, errOffline):
		return CodeOffline
	}
	return CodeFailed
}

// fallbackSpeed applies when auto is switched off before any manual speed was
// seen in this session.
const fallbackSpeed = 4

// execute returns the command's ID even when it fails, so the widget can match
// the result. Success means the purifier accepted the message; its new state
// follows in a snapshot.
func (a *App) execute(ctx context.Context, line []byte, reconnect func()) (string, error) {
	var c Command
	if err := json.Unmarshal(line, &c); err != nil {
		return "", fmt.Errorf("%w: malformed JSON", errInvalid)
	}
	if c.Op == OpRefresh {
		if a.session == nil {
			reconnect()
			return c.ID, nil
		}
		for _, request := range []dyson.Request{dyson.RequestState, dyson.RequestSensors, dyson.RequestFaults} {
			if err := a.session.Request(ctx, request); err != nil {
				return c.ID, err
			}
		}
		return c.ID, nil
	}
	settings, err := a.settings(c)
	if err != nil {
		return c.ID, fmt.Errorf("%w: %v", errInvalid, err)
	}
	if a.session == nil || !a.state.Known() {
		return c.ID, errOffline
	}
	return c.ID, a.session.Set(ctx, settings)
}

func (a *App) settings(c Command) (dyson.Settings, error) {
	if c.Op == OpSetSpeed {
		if c.Speed == nil {
			return nil, errors.New("setSpeed needs speed")
		}
		return dyson.Speed(*c.Speed)
	}
	if c.On == nil {
		return nil, fmt.Errorf("%q needs on", c.Op)
	}
	switch c.Op {
	case OpSetPower:
		return dyson.Power(*c.On), nil
	case OpSetNight:
		return dyson.Night(*c.On), nil
	case OpSetAuto:
		if *c.On {
			return dyson.Auto(), nil
		}
		// Leaving auto needs a speed to go to.
		speed := a.state.ManualSpeed()
		if speed < dyson.MinSpeed {
			speed = fallbackSpeed
		}
		return dyson.Speed(speed)
	}
	return nil, fmt.Errorf("unknown op %q", c.Op)
}
