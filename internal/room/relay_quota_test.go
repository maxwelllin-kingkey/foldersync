package room

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pion/webrtc/v4"
)

// The service refusing relay credentials because the network's daily count is
// used up is told apart from every other refusal, and the room remembers it
// so the app can say "used up", not "blocked".
func TestRelayQuotaRefusalIsRemembered(t *testing.T) {
	var answer atomic.Value
	answer.Store("quota")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		switch answer.Load() {
		case "quota":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"relay_quota_exceeded","message":"used up"},"limit":8}`))
		case "busy":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"drop_rate_limited","message":"slow down"}}`))
		default:
			_, _ = w.Write([]byte(`{"iceServers":[{"urls":["turn:relay.example:3478?transport=udp"],"username":"u","credential":"c"}]}`))
		}
	}))
	defer server.Close()

	member := New(Config{Origin: server.URL, Room: "test", Name: "test"}, nil, nil)
	if _, err := member.relayServers(); !errors.Is(err, ErrRelayQuota) {
		t.Fatalf("quota refusal: got %v, want ErrRelayQuota", err)
	}
	if !member.RelayQuotaUsed() {
		t.Fatal("the room does not remember the quota refusal")
	}

	// A different 429 (too many requests at once) is not the daily count.
	answer.Store("busy")
	if _, err := iceServers(t.Context(), server.URL, true); err == nil || errors.Is(err, ErrRelayQuota) {
		t.Fatalf("rate limit: got %v, want a plain error", err)
	}

	// Credentials granted again clear it.
	answer.Store("ok")
	if _, err := member.relayServers(); err != nil {
		t.Fatalf("credentials: %v", err)
	}
	if member.RelayQuotaUsed() {
		t.Fatal("the quota refusal is still reported after credentials were granted")
	}
}

// The app adds UDP 53 beside each UDP 3478 address; nothing else changes.
func TestWithPort53(t *testing.T) {
	in := []webrtc.ICEServer{
		{URLs: []string{"stun:relay.example:3478", "stun:relay.example:443"}},
		{URLs: []string{"turn:relay.example:3478?transport=udp", "turn:relay.example:443?transport=udp", "turn:relay.example:3478?transport=tcp"}, Username: "u", Credential: "c"},
	}
	out := withPort53(in)
	want := [][]string{
		{"stun:relay.example:3478", "stun:relay.example:443", "stun:relay.example:53"},
		{"turn:relay.example:3478?transport=udp", "turn:relay.example:443?transport=udp", "turn:relay.example:3478?transport=tcp", "turn:relay.example:53?transport=udp"},
	}
	for index := range want {
		if strings.Join(out[index].URLs, " ") != strings.Join(want[index], " ") {
			t.Fatalf("server %d: got %v, want %v", index, out[index].URLs, want[index])
		}
	}
	if len(in[0].URLs) != 2 || out[1].Username != "u" {
		t.Fatal("the input was changed, or the credential lost")
	}
}
