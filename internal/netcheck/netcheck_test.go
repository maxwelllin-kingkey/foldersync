package netcheck

import (
	"context"
	"net"
	"reflect"
	"testing"

	"github.com/pion/stun/v3"
)

func TestTargets(t *testing.T) {
	if got := Targets([]string{"stun:stun.example.net:3478"}); !reflect.DeepEqual(got, []string{"stun.example.net:3478", "stun.example.net:53"}) {
		t.Fatalf("one server: %v", got)
	}
	if got := Targets([]string{"stun:a.example.net:3478", "stun:b.example.net:19302", "turn:x:3478"}); !reflect.DeepEqual(got, []string{"a.example.net:3478", "b.example.net:19302"}) {
		t.Fatalf("two servers: %v", got)
	}
	if got := Targets([]string{"stun:c.example.net"}); !reflect.DeepEqual(got, []string{"c.example.net:3478", "c.example.net:53"}) {
		t.Fatalf("no port: %v", got)
	}
}

// fakeServer answers binding requests with the address it is told to report.
func fakeServer(t *testing.T, report func(from *net.UDPAddr) *net.UDPAddr) string {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buffer := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFromUDP(buffer)
			if err != nil {
				return
			}
			request := &stun.Message{Raw: append([]byte(nil), buffer[:n]...)}
			if request.Decode() != nil {
				continue
			}
			mapped := report(from)
			response := stun.MustBuild(stun.NewTransactionIDSetter(request.TransactionID), stun.BindingSuccess,
				&stun.XORMappedAddress{IP: mapped.IP, Port: mapped.Port})
			_, _ = conn.WriteToUDP(response.Raw, from)
		}
	}()
	return conn.LocalAddr().String()
}

func TestProbeKinds(t *testing.T) {
	same := func(from *net.UDPAddr) *net.UDPAddr { return &net.UDPAddr{IP: net.IPv4(203, 0, 113, 7), Port: 40000} }
	a, b := fakeServer(t, same), fakeServer(t, same)
	if got := Probe(context.Background(), []string{a, b}); got.Kind != Direct || got.Public != "203.0.113.7:40000" {
		t.Fatalf("same mapping: %+v", got)
	}
	other := fakeServer(t, func(from *net.UDPAddr) *net.UDPAddr { return &net.UDPAddr{IP: net.IPv4(203, 0, 113, 7), Port: 40001} })
	if got := Probe(context.Background(), []string{a, other}); got.Kind != Restricted {
		t.Fatalf("a new mapping per destination: %+v", got)
	}
	// A port nobody answers on: UDP is blocked.
	silent, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	if got := Probe(context.Background(), []string{silent.LocalAddr().String()}); got.Kind != Blocked {
		t.Fatalf("no answer: %+v", got)
	}
	if got := Probe(context.Background(), []string{"nonexistent.invalid:3478"}); got.Kind != Offline {
		t.Fatalf("unresolvable: %+v", got)
	}
}
