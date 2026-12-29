package dyson_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"omarchy-dyson/dyson"
	"omarchy-dyson/dyson/dysontest"
)

func await(t *testing.T, s *dyson.Session, state *dyson.State, ready func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !ready() {
		select {
		case payload := <-s.Messages():
			if _, err := state.Apply(payload); err != nil {
				t.Fatal(err)
			}
		case <-deadline:
			t.Fatal("the expected state never arrived")
		}
	}
}

func TestSessionReadsAndChangesState(t *testing.T) {
	purifier := dysontest.Start(t)
	s, err := dyson.Dial(t.Context(), purifier.Address(), dysontest.Serial, dysontest.Password)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var state dyson.State
	await(t, s, &state, func() bool { return state.Known() && state.PM25() != nil })
	if !state.Auto() || *state.PM25() != 7 {
		t.Fatalf("unexpected first state: %+v", state)
	}
	settings, _ := dyson.Speed(3)
	if err := s.Set(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
	await(t, s, &state, func() bool { return state.Speed() != nil && *state.Speed() == 3 && !state.Auto() })
}

func TestDialReportsRefusedPassword(t *testing.T) {
	purifier := dysontest.Start(t)
	_, err := dyson.Dial(t.Context(), purifier.Address(), dysontest.Serial, "outdated")
	if !errors.Is(err, dyson.ErrUnauthorized) {
		t.Fatalf("err = %v", err)
	}
}

func TestDialReportsRefusedSubscription(t *testing.T) {
	for _, topic := range []string{"current", "faults"} {
		purifier := dysontest.Start(t)
		purifier.Refuse("897/" + dysontest.Serial + "/status/" + topic)
		if s, err := dyson.Dial(t.Context(), purifier.Address(), dysontest.Serial, dysontest.Password); err == nil {
			s.Close()
			t.Errorf("refused subscription to %s not noticed", topic)
		}
	}
}

func TestSessionReportsLostConnection(t *testing.T) {
	purifier := dysontest.Start(t)
	s, err := dyson.Dial(t.Context(), purifier.Address(), dysontest.Serial, dysontest.Password)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	purifier.Disconnect()
	dysontest.Receive(t, s.Lost(), "the loss")
}

func TestDialRejectsUnsafeSerial(t *testing.T) {
	for _, serial := range []string{"", "#", "a/b", "a b"} {
		if _, err := dyson.Dial(t.Context(), "127.0.0.1:1", serial, "x"); err == nil {
			t.Errorf("serial %q accepted", serial)
		}
	}
}

func TestDialFailures(t *testing.T) {
	if _, err := dyson.Dial(t.Context(), "no-port", dysontest.Serial, "x"); err == nil {
		t.Error("address without a port accepted")
	}
	// Nothing listens on port 1.
	if _, err := dyson.Dial(t.Context(), "127.0.0.1:1", dysontest.Serial, "x"); err == nil || errors.Is(err, dyson.ErrUnauthorized) {
		t.Errorf("closed port = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if s, err := dyson.Dial(ctx, dysontest.Start(t).Address(), dysontest.Serial, dysontest.Password); err == nil {
		s.Close()
		t.Error("connected despite cancellation")
	}
}

func TestSendingFailsOnceConnectionIsLost(t *testing.T) {
	purifier := dysontest.Start(t)
	s, err := dyson.Dial(t.Context(), purifier.Address(), dysontest.Serial, dysontest.Password)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	purifier.Disconnect()
	dysontest.Receive(t, s.Lost(), "the loss")
	if err := s.Set(t.Context(), dyson.Power(true)); err == nil {
		t.Error("command reported as sent")
	}
	if err := s.Request(t.Context(), dyson.RequestState); err == nil {
		t.Error("request reported as sent")
	}
}
