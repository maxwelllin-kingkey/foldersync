package room_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"streaming-cdn-sync/internal/room"
	"streaming-cdn-sync/internal/testroom"
)

type tunnelHandler struct {
	mu       sync.Mutex
	ready    chan *room.Peer
	control  chan string
	received bytes.Buffer
	done     chan struct{}
	want     int
}

func (h *tunnelHandler) OnPeerReady(peer *room.Peer) { h.ready <- peer }
func (h *tunnelHandler) OnPeerGone(*room.Peer)       {}
func (h *tunnelHandler) OnControl(_ *room.Peer, kind string, _ []byte) {
	h.control <- kind
}
func (h *tunnelHandler) OnBulk(_ *room.Peer, _ bool, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.received.Write(data)
	if h.received.Len() == h.want {
		close(h.done)
	}
}

// Two apps that reach each other only through the tunnel: the hello, a
// control packet and 12 MiB of bulk messages (three times the flow-control
// window) arrive whole and in order, through the service's tunnel.
// FOLDERSYNC_TUNNEL_ORIGIN runs it against a real service instead.
func TestTunnelCarriesControlAndBulk(t *testing.T) {
	server := testroom.Start()
	defer server.Close()
	origin, roomCode := server.URL, "tunneltest"
	if real := os.Getenv("FOLDERSYNC_TUNNEL_ORIGIN"); real != "" {
		var raw [8]byte
		_, _ = rand.Read(raw[:])
		origin, roomCode = real, fmt.Sprintf("tun%x", raw)
	}
	const size = 12 << 20
	payload := make([]byte, size)
	_, _ = rand.Read(payload)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	handlers := []*tunnelHandler{}
	for _, name := range []string{"a", "b"} {
		handler := &tunnelHandler{ready: make(chan *room.Peer, 4), control: make(chan string, 4), done: make(chan struct{}), want: size}
		handlers = append(handlers, handler)
		member := room.New(room.Config{Origin: origin, Room: roomCode, Name: name, ForceTunnel: true, ICEServers: nil, Caps: []string{"sync/1"}}, handler, nil)
		go func() { _ = member.Run(ctx) }()
		time.Sleep(300 * time.Millisecond) // a joins first, so b offers
	}
	var sender *room.Peer
	select {
	case sender = <-handlers[0].ready:
	case <-ctx.Done():
		t.Fatal("the tunnel never came up")
	}
	select {
	case <-handlers[1].ready:
	case <-ctx.Done():
		t.Fatal("the other side never saw the hello")
	}
	if !sender.Relayed() {
		t.Fatal("a tunneled peer must count as relayed (the relay's limits apply)")
	}
	if err := sender.SendControl(map[string]string{"t": "ping-test"}); err != nil {
		t.Fatal(err)
	}
	select {
	case kind := <-handlers[1].control:
		if kind != "ping-test" {
			t.Fatalf("control packet %q", kind)
		}
	case <-ctx.Done():
		t.Fatal("the control packet did not arrive")
	}
	for offset := 0; offset < size; offset += 64 << 10 {
		if err := sender.SendBulk(ctx, payload[offset:offset+64<<10]); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-handlers[1].done:
	case <-ctx.Done():
		t.Fatalf("only %d of %d bytes arrived", handlers[1].received.Len(), size)
	}
	if sha256.Sum256(handlers[1].received.Bytes()) != sha256.Sum256(payload) {
		t.Fatal("the bytes changed on the way")
	}
	if origin == server.URL && server.Config.Handler.(*testroom.Server).Tunneled < size/(64<<10) {
		t.Fatal("the frames did not pass through the tunnel")
	}
}
