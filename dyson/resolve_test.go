package dyson

import (
	"net"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func reply(t *testing.T, name string, ip [4]byte, response bool) []byte {
	t.Helper()
	packet, err := (&dnsmessage.Message{
		Header: dnsmessage.Header{Response: response},
		Answers: []dnsmessage.Resource{{
			// Responders set the cache-flush bit on the class.
			Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(name), Class: dnsmessage.ClassINET | 1<<15},
			Body:   &dnsmessage.AResource{A: ip},
		}},
	}).Pack()
	if err != nil {
		t.Fatal(err)
	}
	return packet
}

func TestAnswerAcceptsOnlyThePurifiersLANAddress(t *testing.T) {
	const name = "16V-EU-ABC.local."
	if address, ok := answer(reply(t, "16v-eu-abc.local.", [4]byte{192, 168, 1, 9}, true), name); !ok || address.String() != "192.168.1.9" {
		t.Fatalf("answer = %v, %v", address, ok)
	}
	for label, packet := range map[string][]byte{
		"other host":     reply(t, "other.local.", [4]byte{192, 168, 1, 9}, true),
		"public address": reply(t, name, [4]byte{8, 8, 8, 8}, true),
		"a query":        reply(t, name, [4]byte{192, 168, 1, 9}, false),
		"garbage":        []byte("garbage"),
	} {
		if _, ok := answer(packet, name); ok {
			t.Errorf("accepted %s", label)
		}
	}
}

func TestQuery(t *testing.T) {
	loopback := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}
	responder, err := net.ListenUDP("udp4", loopback)
	if err != nil {
		t.Fatal(err)
	}
	defer responder.Close()
	client, err := net.ListenUDP("udp4", loopback)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	answered := reply(t, "SERIAL.local.", [4]byte{10, 0, 0, 5}, true)
	go func() {
		buffer := make([]byte, 1500)
		for ignored := false; ; ignored = true { // Drop the first query.
			_, peer, err := responder.ReadFromUDP(buffer)
			if err != nil {
				return
			}
			if ignored {
				_, _ = responder.WriteToUDP(answered, peer)
			}
		}
	}()
	address, err := query(t.Context(), "SERIAL", 3*time.Second, []*net.UDPConn{client}, responder.LocalAddr().(*net.UDPAddr))
	if err != nil || address.String() != "10.0.0.5" {
		t.Fatalf("query = %v, %v", address, err)
	}
	if _, err := query(t.Context(), "OTHER", 50*time.Millisecond, nil, responder.LocalAddr().(*net.UDPAddr)); err == nil {
		t.Fatal("no answer should be an error")
	}
}
