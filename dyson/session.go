package dyson

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
)

const (
	connectTimeout = 10 * time.Second
	publishTimeout = 5 * time.Second
	// Real messages stay below 2 KB.
	maxMessageBytes = 64 << 10
	// The return code MQTT 3.1.1 uses in place of the granted QoS.
	subscriptionRefused = 0x80
)

// ErrUnauthorized means the purifier refused the serial or local password.
// The password changes when the purifier's Wi-Fi is set up again.
var ErrUnauthorized = errors.New("the purifier refused the local password")

// Session is one MQTT connection. It never reconnects: a lost session is
// reported on Lost, and the caller dials a new one with a fresh client ID,
// because the purifier may reset a reconnect that reuses one.
type Session struct {
	client   mqtt.Client
	serial   string
	messages chan []byte
	lost     chan error
	done     chan struct{}
}

// Dial connects, subscribes and asks for the current state.
func Dial(ctx context.Context, address, serial, password string) (*Session, error) {
	if !ValidSerial(serial) {
		return nil, errors.New("invalid serial number")
	}
	if _, _, err := net.SplitHostPort(address); err != nil {
		return nil, fmt.Errorf("invalid purifier address: %w", err)
	}
	s := &Session{
		serial:   serial,
		messages: make(chan []byte, 64),
		lost:     make(chan error, 1),
		done:     make(chan struct{}),
	}
	options := mqtt.NewClientOptions().
		AddBroker("tcp://" + address).
		SetProtocolVersion(4).
		SetClientID(clientID()).
		SetUsername(serial).
		SetPassword(password).
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectRetry(false).
		SetConnectTimeout(connectTimeout).
		SetWriteTimeout(publishTimeout).
		SetKeepAlive(60 * time.Second).
		SetPingTimeout(10 * time.Second).
		SetMaxIncomingPacketSize(maxMessageBytes).
		SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil))).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) { s.lost <- err })
	s.client = mqtt.NewClient(options)

	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	if err := wait(ctx, s.client.Connect()); err != nil {
		s.Close()
		if errors.Is(err, packets.ErrorRefusedBadUsernameOrPassword) || errors.Is(err, packets.ErrorRefusedNotAuthorised) {
			return nil, ErrUnauthorized
		}
		return nil, fmt.Errorf("connect to purifier: %w", err)
	}
	for _, topic := range statusTopics(serial) {
		if err := s.subscribe(ctx, topic); err != nil {
			s.Close()
			return nil, fmt.Errorf("subscribe to %s: %w", topic, err)
		}
	}
	for _, request := range []Request{RequestState, RequestSensors, RequestFaults} {
		if err := s.Request(ctx, request); err != nil {
			s.Close()
			return nil, err
		}
	}
	return s, nil
}

func (s *Session) subscribe(ctx context.Context, topic string) error {
	token := s.client.Subscribe(topic, 1, s.receive)
	if err := wait(ctx, token); err != nil {
		return err
	}
	// Paho does not treat a refusal as an error.
	if granted, ok := token.(*mqtt.SubscribeToken); ok && granted.Result()[topic] == subscriptionRefused {
		return errors.New("refused by the purifier")
	}
	return nil
}

// clientID stays within the 23 characters the HJ10 accepts.
func clientID() string {
	random := make([]byte, 6)
	_, _ = rand.Read(random) // Never fails.
	return "omarchy-" + hex.EncodeToString(random)
}

func (s *Session) receive(_ mqtt.Client, message mqtt.Message) {
	select {
	case s.messages <- message.Payload():
	case <-s.done:
	}
}

// Messages delivers raw payloads for State.Apply.
func (s *Session) Messages() <-chan []byte { return s.messages }

// Lost delivers at most one error, when the connection breaks.
func (s *Session) Lost() <-chan error { return s.lost }

func (s *Session) Request(ctx context.Context, r Request) error {
	payload, err := requestPayload(r)
	if err != nil {
		return err
	}
	return s.publish(ctx, payload)
}

// Set changes settings. The purifier answers with a state change.
func (s *Session) Set(ctx context.Context, settings Settings) error {
	payload, err := settingsPayload(settings)
	if err != nil {
		return err
	}
	return s.publish(ctx, payload)
}

func (s *Session) publish(ctx context.Context, payload []byte) error {
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	if err := wait(ctx, s.client.Publish(commandTopic(s.serial), 1, false, payload)); err != nil {
		return fmt.Errorf("send to purifier: %w", err)
	}
	return nil
}

// Close ends the session. It must be called once.
func (s *Session) Close() {
	close(s.done)
	s.client.Disconnect(100)
}

func wait(ctx context.Context, token mqtt.Token) error {
	select {
	case <-token.Done():
		return token.Error()
	case <-ctx.Done():
		return ctx.Err()
	}
}
