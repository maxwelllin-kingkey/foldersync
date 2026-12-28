package room

import (
	"reflect"
	"testing"

	"streaming-cdn-sync/internal/pcp"
)

type orderHandler struct{ events []string }

func (h *orderHandler) OnPeerReady(*Peer)                        { h.events = append(h.events, "ready") }
func (h *orderHandler) OnPeerGone(*Peer)                         {}
func (h *orderHandler) OnControl(_ *Peer, kind string, _ []byte) { h.events = append(h.events, kind) }
func (h *orderHandler) OnBulk(*Peer, bool, []byte)               {}

// Packets read before the other side's hello (versions up to 0.10.2 can send
// their folders first) are handed on after it, in their order, not lost.
func TestPacketsBeforeHello(t *testing.T) {
	handler := &orderHandler{}
	peer := &Peer{room: New(Config{}, handler, nil)}
	hello := mustJSON(Hello{T: "hello", Protocol: pcp.Protocol, V: pcp.Version, App: pcp.App, Caps: []string{pcp.CapSync}})
	peer.onControlMessage([]byte(`{"t":"sync-folders"}`))
	peer.onControlMessage([]byte(`{"t":"sync-changed"}`))
	if len(handler.events) != 0 {
		t.Fatalf("handed on before the hello: %v", handler.events)
	}
	peer.onControlMessage(hello)
	peer.onControlMessage([]byte(`{"t":"sync-index"}`))
	peer.onControlMessage(hello) // a rebuilt connection says it again
	want := []string{"ready", "sync-folders", "sync-changed", "sync-index"}
	if !reflect.DeepEqual(handler.events, want) {
		t.Fatalf("got %v, want %v", handler.events, want)
	}

	// Only so many are kept.
	peer = &Peer{room: New(Config{}, &orderHandler{}, nil)}
	for range maxEarly + 10 {
		peer.onControlMessage([]byte(`{"t":"sync-changed"}`))
	}
	if len(peer.early) != maxEarly {
		t.Fatalf("%d packets kept", len(peer.early))
	}
}
