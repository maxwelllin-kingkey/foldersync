// Package netcheck tells what this network allows: whether other devices
// can reach this one directly, or whether connections will go through the
// relay (which has a daily allowance).
//
// From one UDP port it asks the discovery (STUN) servers, on two server
// ports, what address they see. No answer: the network blocks UDP, and every
// connection uses the relay. The same address from both: the router keeps
// one public address per port, and direct connections work. Different
// addresses: the router picks a new one per destination (a "symmetric" NAT),
// and a direct connection fails with devices on similar networks, which then
// use the relay.
package netcheck

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/pion/stun/v3"
)

// Kind is what the network allows.
type Kind string

const (
	Unknown    Kind = ""           // not checked yet
	Direct     Kind = "direct"     // direct connections work
	Restricted Kind = "restricted" // direct fails with devices on similar networks
	Blocked    Kind = "blocked"    // UDP blocked: everything goes through the relay
	Offline    Kind = "offline"    // the servers could not be found (no network)
)

// Result is one check.
type Result struct {
	Kind Kind `json:"kind"`
	// Public is the address the servers saw ("" when none answered).
	Public string `json:"public,omitempty"`
	// Checked: Unix milliseconds.
	Checked int64 `json:"checked"`
}

// Targets turns discovery server URLs ("stun:host:port") into the addresses
// to ask. With a single server port, the same host is also asked on port 53
// (discovery servers commonly answer there), so two destinations compare.
func Targets(urls []string) []string {
	var targets []string
	seen := map[string]bool{}
	add := func(target string) {
		if !seen[target] {
			seen[target] = true
			targets = append(targets, target)
		}
	}
	for _, raw := range urls {
		if !strings.HasPrefix(raw, "stun:") {
			continue
		}
		hostPort := strings.TrimPrefix(raw, "stun:")
		if parsed, err := url.Parse("stun://" + hostPort); err == nil && parsed.Host != "" {
			hostPort = parsed.Host
		}
		host, port, err := net.SplitHostPort(hostPort)
		if err != nil {
			host, port = hostPort, "3478"
		}
		add(net.JoinHostPort(host, port))
		if len(urls) == 1 {
			add(net.JoinHostPort(host, "53"))
		}
	}
	return targets
}

// Probe checks the network against targets (host:port).
func Probe(ctx context.Context, targets []string) Result {
	result := Result{Checked: time.Now().UnixMilli()}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		result.Kind = Offline
		return result
	}
	defer conn.Close()
	var seen []string
	resolved := 0
	for _, target := range targets {
		if ctx.Err() != nil {
			break
		}
		address, err := net.ResolveUDPAddr("udp4", target)
		if err != nil {
			continue
		}
		resolved++
		if mapped, err := ask(conn, address); err == nil {
			seen = append(seen, mapped)
		}
	}
	switch {
	case resolved == 0:
		result.Kind = Offline
	case len(seen) == 0:
		result.Kind = Blocked
	default:
		result.Public = seen[0]
		result.Kind = Direct
		for _, other := range seen[1:] {
			if other != seen[0] {
				result.Kind = Restricted
			}
		}
	}
	return result
}

// ask sends a binding request (twice, a lost packet is not a block) and returns the mapped address.
func ask(conn *net.UDPConn, address *net.UDPAddr) (string, error) {
	buffer := make([]byte, 1500)
	for attempt := 0; attempt < 2; attempt++ {
		request := stun.MustBuild(stun.TransactionID, stun.BindingRequest)
		if _, err := conn.WriteToUDP(request.Raw, address); err != nil {
			return "", err
		}
		_ = conn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
		for {
			n, from, err := conn.ReadFromUDP(buffer)
			if err != nil {
				break // timed out: try again
			}
			if !from.IP.Equal(address.IP) || from.Port != address.Port {
				continue
			}
			response := &stun.Message{Raw: append([]byte(nil), buffer[:n]...)}
			if response.Decode() != nil || response.TransactionID != request.TransactionID {
				continue
			}
			var mapped stun.XORMappedAddress
			if err := mapped.GetFrom(response); err != nil {
				return "", err
			}
			return mapped.String(), nil
		}
	}
	return "", errors.New("no answer")
}

// Addresses is a fingerprint of this computer's network addresses: when it
// changes (another Wi-Fi, a cable, a VPN), the network is checked again.
func Addresses() string {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	var list []string
	for _, address := range addresses {
		if ip, ok := address.(*net.IPNet); ok && !ip.IP.IsLoopback() && !ip.IP.IsLinkLocalUnicast() {
			list = append(list, ip.String())
		}
	}
	return strings.Join(list, ",")
}
