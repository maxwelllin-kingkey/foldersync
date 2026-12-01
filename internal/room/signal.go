// Package room joins a Drop room (PCP/1 §4) and keeps one WebRTC connection
// to every other member, with the control and bulk channels of §5.2.
package room

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"
)

// Member is a room member as the signalling service describes it.
type Member struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	JoinedAt string `json:"joinedAt"`
}

type serverMessage struct {
	Type   string          `json:"type"`
	Self   Member          `json:"self"`
	Peers  []Member        `json:"peers"`
	Peer   Member          `json:"peer"`
	PeerID string          `json:"peerId"`
	From   string          `json:"from"`
	Data   json.RawMessage `json:"data"`
	Code   string          `json:"code"`
}

// signalData is the content of a "signal" (§4.4). Client marks a desktop sync
// member: web members ignore the field, desktop members learn from it that
// the other side is a desktop too (relay fallback differs, see peer.go).
type signalData struct {
	Kind        string                     `json:"kind"`
	Description *webrtc.SessionDescription `json:"description,omitempty"`
	Candidate   *webrtc.ICECandidateInit   `json:"candidate,omitempty"`
	Client      string                     `json:"client,omitempty"`
	// Fresh: on "relay" between two desktops, the connection is rebuilt with relay servers.
	Fresh bool `json:"fresh,omitempty"`
}

// ClientName is what a desktop sync member puts in its signals.
const ClientName = "drop-sync"

// signaling is the WebSocket to /api/drop/rooms/<room>/socket.
type signaling struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (s *signaling) send(ctx context.Context, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return s.conn.Write(writeCtx, websocket.MessageText, data)
}

func dialSignaling(ctx context.Context, origin, room, name, key string) (*signaling, error) {
	base, err := url.Parse(origin)
	if err != nil {
		return nil, err
	}
	scheme := "wss"
	if base.Scheme == "http" {
		scheme = "ws"
	}
	target := url.URL{Scheme: scheme, Host: base.Host, Path: "/api/drop/rooms/" + room + "/socket"}
	query := target.Query()
	query.Set("name", name)
	query.Set("key", key)
	target.RawQuery = query.Encode()
	conn, _, err := websocket.Dial(ctx, target.String(), &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{origin}}})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(1 << 20)
	return &signaling{conn: conn}, nil
}

// iceServers fetches the discovery servers (STUN, free) or, with relay, the
// relay credentials (TURN, each an hour, a few a day per network).
func iceServers(ctx context.Context, origin string, relay bool) ([]webrtc.ICEServer, error) {
	method, path := http.MethodGet, "/api/drop/ice"
	if relay {
		method, path = http.MethodPost, "/api/drop/relay"
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(origin, "/")+path, bytes.NewReader(nil))
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 15 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("room: %s answered %d", path, response.StatusCode)
	}
	var body struct {
		IceServers []webrtc.ICEServer `json:"iceServers"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		return nil, err
	}
	if len(body.IceServers) == 0 {
		return nil, errors.New("room: no ICE servers")
	}
	return body.IceServers, nil
}

// DiscoveryServers lists the service's discovery (STUN) server URLs, for
// checking what the network allows (netcheck).
func DiscoveryServers(ctx context.Context, origin string) ([]string, error) {
	servers, err := iceServers(ctx, origin, false)
	if err != nil {
		return nil, err
	}
	var urls []string
	for _, server := range servers {
		urls = append(urls, server.URLs...)
	}
	return urls, nil
}
