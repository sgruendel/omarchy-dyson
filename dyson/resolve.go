package dyson

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

const (
	mdnsQueries        = 3
	mdnsResendInterval = 300 * time.Millisecond
)

var mdnsGroup = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// Resolve looks up the purifier's current address over mDNS, where it is
// called <serial>.local. It asks from every active IPv4 interface, as a full
// mDNS client on port 5353: firewalls such as Omarchy's ufw let replies to the
// multicast group through, but not replies sent to a random port.
func Resolve(ctx context.Context, serial string, window time.Duration) (netip.Addr, error) {
	if !ValidSerial(serial) {
		return netip.Addr{}, errors.New("invalid serial number")
	}
	var connections []*net.UDPConn
	defer func() {
		for _, c := range connections {
			_ = c.Close()
		}
	}()
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagMulticast == 0 {
			continue
		}
		conn, err := net.ListenMulticastUDP("udp4", &iface, mdnsGroup)
		if err != nil {
			continue // No IPv4 address, for example.
		}
		connections = append(connections, conn)
		_ = ipv4.NewPacketConn(conn).SetMulticastInterface(&iface)
	}
	return query(ctx, serial, window, connections, mdnsGroup)
}

func query(ctx context.Context, serial string, window time.Duration, connections []*net.UDPConn, group *net.UDPAddr) (netip.Addr, error) {
	ctx, cancel := context.WithTimeout(ctx, window)
	defer cancel()
	name, err := dnsmessage.NewName(serial + ".local.")
	if err != nil {
		return netip.Addr{}, err
	}
	question, err := (&dnsmessage.Message{Questions: []dnsmessage.Question{{
		Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET,
	}}}).Pack()
	if err != nil {
		return netip.Addr{}, err
	}
	found := make(chan netip.Addr, 1)
	for _, conn := range connections {
		_ = conn.SetReadDeadline(time.Now().Add(window))
		go func() {
			buffer := make([]byte, 9000)
			for {
				n, _, err := conn.ReadFromUDP(buffer)
				if err != nil {
					return
				}
				if address, ok := answer(buffer[:n], name.String()); ok {
					select {
					case found <- address:
					default:
					}
				}
			}
		}()
	}
	resend := time.NewTicker(mdnsResendInterval)
	defer resend.Stop()
	for sent := 0; ; {
		if sent < mdnsQueries {
			for _, conn := range connections {
				_, _ = conn.WriteToUDP(question, group)
			}
			sent++
		}
		select {
		case address := <-found:
			return address, nil
		case <-ctx.Done():
			return netip.Addr{}, errors.New("the purifier did not answer on the local network")
		case <-resend.C:
		}
	}
}

// answer finds the A record for name. Only LAN addresses are accepted, since
// the local password is sent there unencrypted.
func answer(packet []byte, name string) (netip.Addr, bool) {
	var message dnsmessage.Message
	if err := message.Unpack(packet); err != nil || !message.Response {
		return netip.Addr{}, false
	}
	for _, resource := range append(message.Answers, message.Additionals...) {
		a, ok := resource.Body.(*dnsmessage.AResource)
		if !ok || !strings.EqualFold(resource.Header.Name.String(), name) {
			continue
		}
		address := netip.AddrFrom4(a.A)
		if address.IsPrivate() || address.IsLinkLocalUnicast() {
			return address, true
		}
	}
	return netip.Addr{}, false
}
