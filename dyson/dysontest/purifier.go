// Package dysontest provides a fake HJ10 for tests. It follows the behavior
// measured on real hardware: it checks the login, refuses long client IDs and
// wildcards, and pushes state changes but never sensor data.
package dysontest

import (
	"encoding/json/v2"
	"maps"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"
)

const (
	Serial   = "XXX-EU-TEST0001"
	Password = "local-password"
)

type Purifier struct {
	listener net.Listener
	mu       sync.Mutex
	state    map[string]string
	conns    map[net.Conn]bool
	logins   int
	refused  string
	requests map[string]int
}

func Start(t testing.TB) *Purifier {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &Purifier{listener: listener, conns: map[net.Conn]bool{}, requests: map[string]int{}, state: map[string]string{
		"fpwr": "ON", "auto": "ON", "fnsp": "AUTO", "fnst": "FAN", "nmod": "OFF",
		"hflr": "0098", "hflt": "EHEP", "cflr": "0095", "cflt": "CARF", "sltm": "OFF",
	}}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go p.serve(conn)
		}
	}()
	t.Cleanup(func() { _ = listener.Close(); p.Disconnect() })
	return p
}

func (p *Purifier) Address() string { return p.listener.Addr().String() }
func (p *Purifier) Port() int       { return p.listener.Addr().(*net.TCPAddr).Port }

// Logins counts accepted connections.
func (p *Purifier) Logins() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.logins
}

// Requests counts the commands received so far by their msg. A command counts
// before it is acknowledged, so the count is current once sending it returns.
func (p *Purifier) Requests() map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.requests)
}

// Receive waits for a value that should arrive almost at once.
func Receive[T any](t testing.TB, from <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-from:
		return value
	case <-time.After(5 * time.Second):
		t.Fatalf("%s never arrived", what)
		panic("unreachable")
	}
}

// Refuse makes the purifier refuse subscriptions to a topic.
func (p *Purifier) Refuse(topic string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refused = topic
}

// Disconnect cuts every connection, as a purifier losing power would.
func (p *Purifier) Disconnect() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for conn := range p.conns {
		_ = conn.Close()
	}
}

func (p *Purifier) serve(conn net.Conn) {
	defer conn.Close()
	packet, err := packets.ReadPacket(conn)
	if err != nil {
		return
	}
	connect, ok := packet.(*packets.ConnectPacket)
	if !ok {
		return
	}
	ack := packets.NewControlPacket(packets.Connack).(*packets.ConnackPacket)
	switch {
	case len(connect.ClientIdentifier) > 23:
		ack.ReturnCode = packets.ErrRefusedIDRejected
	case connect.Username != Serial || string(connect.Password) != Password:
		ack.ReturnCode = packets.ErrRefusedNotAuthorised
	}
	if ack.Write(conn) != nil || ack.ReturnCode != packets.Accepted {
		return
	}
	p.mu.Lock()
	p.conns[conn] = true
	p.logins++
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.conns, conn)
		p.mu.Unlock()
	}()
	for {
		packet, err := packets.ReadPacket(conn)
		if err != nil {
			return
		}
		switch packet := packet.(type) {
		case *packets.SubscribePacket:
			ack := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
			ack.MessageID = packet.MessageID
			p.mu.Lock()
			refused := p.refused
			p.mu.Unlock()
			for _, topic := range packet.Topics {
				code := byte(1)
				if topic == refused || strings.ContainsAny(topic, "#+") {
					code = 0x80
				}
				ack.ReturnCodes = append(ack.ReturnCodes, code)
			}
			err = ack.Write(conn)
		case *packets.PublishPacket:
			ack := packets.NewControlPacket(packets.Puback).(*packets.PubackPacket)
			ack.MessageID = packet.MessageID
			message := p.parse(packet)
			if err = ack.Write(conn); err == nil {
				err = p.answer(conn, message)
			}
		case *packets.PingreqPacket:
			err = packets.NewControlPacket(packets.Pingresp).Write(conn)
		case *packets.DisconnectPacket:
			return
		}
		if err != nil {
			return
		}
	}
}

type command struct {
	Msg  string            `json:"msg"`
	Data map[string]string `json:"data"`
}

// parse returns an empty command for anything the purifier would ignore.
func (p *Purifier) parse(packet *packets.PublishPacket) command {
	var message command
	if packet.TopicName != "897/"+Serial+"/command" || json.Unmarshal(packet.Payload, &message) != nil {
		return command{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests[message.Msg]++
	return message
}

func (p *Purifier) answer(conn net.Conn, message command) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch message.Msg {
	case "REQUEST-CURRENT-STATE":
		return send(conn, "current", map[string]any{"msg": "CURRENT-STATE", "product-state": p.state})
	case "REQUEST-PRODUCT-ENVIRONMENT-CURRENT-SENSOR-DATA":
		return send(conn, "current", map[string]any{"msg": "ENVIRONMENTAL-CURRENT-SENSOR-DATA", "data": map[string]string{
			"pm25": "0008", "p25r": "0007", "pm10": "0011", "p10r": "0010", "sltm": "OFF",
		}})
	case "REQUEST-CURRENT-FAULTS":
		return send(conn, "faults", map[string]any{"msg": "CURRENT-FAULTS",
			"product-errors": map[string]string{"amf5": "OK"}, "product-warnings": map[string]string{"fltr": "OK"}})
	case "STATE-SET":
		before := maps.Clone(p.state)
		maps.Copy(p.state, message.Data)
		if p.state["auto"] == "ON" {
			p.state["fnsp"] = "AUTO"
		}
		p.state["fnst"] = "OFF"
		if p.state["fpwr"] == "ON" {
			p.state["fnst"] = "FAN"
		}
		pairs := map[string][]string{}
		for key, value := range p.state {
			pairs[key] = []string{before[key], value}
		}
		return send(conn, "current", map[string]any{"msg": "STATE-CHANGE", "product-state": pairs})
	}
	return nil
}

func send(conn net.Conn, topic string, message any) error {
	payload, err := json.Marshal(message)
	if err != nil {
		return err
	}
	packet := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
	packet.TopicName = "897/" + Serial + "/status/" + topic
	packet.Payload = payload
	return packet.Write(conn)
}
