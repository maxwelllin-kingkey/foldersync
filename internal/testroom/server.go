// Package testroom is a stand-in for the Drop room service (PCP/1 §4) for
// tests: one room, welcome, peer-joined, peer-left and signal forwarding.
package testroom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"

	"github.com/coder/websocket"

	"streaming-cdn-sync/internal/room"
)

// Start runs a room service on a local port; close it when done.
func Start() *httptest.Server {
	return httptest.NewServer(&Server{members: map[string]*websocket.Conn{}, names: map[string]string{}})
}

// Server is a stand-in for the Drop room service (PCP/1 §4): welcome,
// peer-joined, peer-left and signal forwarding, one room.
type Server struct {
	mu      sync.Mutex
	members map[string]*websocket.Conn
	names   map[string]string
	next    int
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/drop/ice" {
		// A discovery server nobody answers: the tests' devices are on this
		// computer and connect by their own addresses.
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"iceServers":[{"urls":["stun:127.0.0.1:9"]}]}`))
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	ctx := r.Context()
	s.mu.Lock()
	s.next++
	id := "peer" + string(rune('0'+s.next))
	peers := []room.Member{}
	for other, name := range s.names {
		peers = append(peers, room.Member{ID: other, Name: name})
	}
	s.members[id] = conn
	s.names[id] = r.URL.Query().Get("name")
	s.mu.Unlock()
	self := room.Member{ID: id, Name: r.URL.Query().Get("name")}
	s.send(ctx, id, map[string]any{"type": "welcome", "self": self, "peers": peers, "capacity": 12})
	s.broadcast(ctx, id, map[string]any{"type": "peer-joined", "peer": self})
	defer func() {
		s.mu.Lock()
		delete(s.members, id)
		delete(s.names, id)
		s.mu.Unlock()
		s.broadcast(context.Background(), id, map[string]any{"type": "peer-left", "peerId": id})
	}()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if string(data) == "ping" {
			continue
		}
		var message struct {
			Type string          `json:"type"`
			To   string          `json:"to"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(data, &message) == nil && message.Type == "signal" {
			s.send(ctx, message.To, map[string]any{"type": "signal", "from": id, "data": message.Data})
		}
	}
}

func (s *Server) send(ctx context.Context, to string, value any) {
	s.mu.Lock()
	conn := s.members[to]
	s.mu.Unlock()
	if conn == nil {
		return
	}
	data, _ := json.Marshal(value)
	_ = conn.Write(ctx, websocket.MessageText, data)
}

func (s *Server) broadcast(ctx context.Context, except string, value any) {
	s.mu.Lock()
	ids := []string{}
	for id := range s.members {
		if id != except {
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.send(ctx, id, value)
	}
}

