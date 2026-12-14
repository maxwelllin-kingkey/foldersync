package room

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

// Config says which room to join and as whom.
type Config struct {
	// Origin is the service, e.g. https://streaming-cdn.ewin888.com.
	Origin string
	// Room is the room code (with its check, app.ValidRoom; PCP/1 §4.1).
	Room string
	// Name is the member name others see.
	Name string
	// Key is this install's page key (16–64 of [A-Za-z0-9_-]): reconnecting
	// with it replaces the old connection instead of adding a second member.
	Key string
	// Caps is what this member announces in its hello.
	Caps []string
	// ICEServers, when set, replaces the service's discovery servers (tests).
	ICEServers []webrtc.ICEServer
	// NoRelay disables the relay fallback (tests on one machine).
	NoRelay bool
	// ForceRelay connects through the relay from the start (testing the
	// relay path on machines that would otherwise connect directly).
	ForceRelay bool
	// ForceTunnel connects only through the tunnel (tunnel.go), for testing
	// it; FOLDERSYNC_FORCE_TUNNEL sets it too.
	ForceTunnel bool
	// LoopbackOnly gathers only 127.0.0.1 (tests on one machine): nothing
	// listens on a network address, so Windows does not ask to allow it.
	LoopbackOnly bool
	// AssumeRelayed treats every connection as relayed although it is not
	// (tests of what is done differently over the relay, on one machine).
	AssumeRelayed bool
}

// Handler receives what peers send.
type Handler interface {
	// OnPeerReady: a peer's control channel is open and it has said hello.
	OnPeerReady(peer *Peer)
	// OnPeerGone: the peer left or its connection closed.
	OnPeerGone(peer *Peer)
	// OnControl: a control packet other than hello (§6.3), with its type.
	OnControl(peer *Peer, kind string, data []byte)
	// OnBulk: a bulk-channel message: a text marker or a binary chunk (§8.2).
	OnBulk(peer *Peer, text bool, data []byte)
}

// Room is this member's place in a room: one connection per other member.
type Room struct {
	config  Config
	handler Handler
	logger  *slog.Logger

	api *webrtc.API

	mu        sync.Mutex
	self      Member
	peers     map[string]*Peer
	signaling *signaling
	// joined: in the room now (welcomed); members: the others there, connected or not.
	joined  bool
	members map[string]bool
	ctx     context.Context
	relay   []webrtc.ICEServer
	relayAt time.Time
	// relayQuotaAt: when the service last refused relay credentials because
	// this network's allowance for the day was used up.
	relayQuotaAt time.Time
}

// New makes a room member; Run joins.
func New(config Config, handler Handler, logger *slog.Logger) *Room {
	if os.Getenv("FOLDERSYNC_FORCE_TUNNEL") != "" {
		config.ForceTunnel = true
	}
	if logger == nil {
		logger = slog.Default()
	}
	settings := webrtc.SettingEngine{}
	if config.LoopbackOnly {
		settings.SetIncludeLoopbackCandidate(true)
		settings.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() && ip.To4() != nil })
		settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	}
	return &Room{config: config, handler: handler, logger: logger, peers: map[string]*Peer{}, api: webrtc.NewAPI(webrtc.WithSettingEngine(settings))}
}

// Presence says whether this member is in the room now, and how many others
// are (connected to or not: a computer still being reached counts).
func (r *Room) Presence() (joined bool, others int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.joined, len(r.members)
}

// Peers lists the connected peers.
func (r *Room) Peers() []*Peer {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := make([]*Peer, 0, len(r.peers))
	for _, peer := range r.peers {
		list = append(list, peer)
	}
	return list
}

// Self is this member as the service named it (empty until joined).
func (r *Room) Self() Member {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.self
}

// Run stays in the room until ctx ends, joining again after a lost connection.
func (r *Room) Run(ctx context.Context) error {
	backoff := time.Second
	for ctx.Err() == nil {
		err := r.session(ctx)
		if ctx.Err() != nil {
			break
		}
		r.logger.Warn("room connection ended", "err", err)
		var closeErr websocket.CloseError
		if errors.As(err, &closeErr) && closeErr.Code == 4003 {
			backoff = time.Minute // the room is full: try again much later
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
	r.closeAll()
	return ctx.Err()
}

func (r *Room) session(ctx context.Context) error {
	servers := r.config.ICEServers
	if servers == nil {
		fetched, err := iceServers(ctx, r.config.Origin, false)
		if err != nil {
			return err
		}
		servers = fetched
	}
	signal, err := dialSignaling(ctx, r.config.Origin, r.config.Room, r.config.Name, r.config.Key)
	if err != nil {
		return err
	}
	defer signal.conn.CloseNow()
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.mu.Lock()
	r.signaling = signal
	r.ctx = sessionCtx
	r.mu.Unlock()
	defer r.closeAll()
	defer func() {
		r.mu.Lock()
		r.joined, r.members = false, nil
		r.mu.Unlock()
	}()

	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-sessionCtx.Done():
				return
			case <-ticker.C:
				signal.mu.Lock()
				_ = signal.conn.Write(sessionCtx, websocket.MessageText, []byte("ping"))
				signal.mu.Unlock()
			}
		}
	}()

	for {
		_, data, err := signal.conn.Read(sessionCtx)
		if err != nil {
			return err
		}
		if string(data) == "pong" {
			continue
		}
		var message serverMessage
		if json.Unmarshal(data, &message) != nil {
			continue
		}
		switch message.Type {
		case "welcome":
			r.mu.Lock()
			r.self = message.Self
			r.joined = true
			r.members = map[string]bool{}
			for _, member := range message.Peers {
				r.members[member.ID] = true
			}
			r.mu.Unlock()
			r.logger.Info("joined the room", "self", message.Self.ID, "others", len(message.Peers))
			// The newcomer offers to everyone already there (§4.4).
			for _, member := range message.Peers {
				peer, err := r.addPeer(member, true, servers)
				if err != nil {
					r.logger.Warn("peer setup failed", "peer", member.ID, "err", err)
					continue
				}
				if err := peer.offer(); err != nil {
					r.logger.Warn("offer failed", "peer", member.ID, "err", err)
				}
			}
		case "peer-joined":
			r.noteMember(message.Peer.ID, true)
			if _, err := r.addPeer(message.Peer, false, servers); err != nil {
				r.logger.Warn("peer setup failed", "peer", message.Peer.ID, "err", err)
			}
		case "peer-left":
			r.noteMember(message.PeerID, false)
			r.removePeer(message.PeerID)
		case "signal":
			var payload signalData
			if json.Unmarshal(message.Data, &payload) != nil {
				continue
			}
			r.mu.Lock()
			peer := r.peers[message.From]
			r.mu.Unlock()
			if peer == nil {
				r.noteMember(message.From, true)
				// A signal from someone not announced yet: they joined after us.
				peer, err = r.addPeer(Member{ID: message.From}, false, servers)
				if err != nil {
					continue
				}
			}
			peer.onSignal(payload)
		case "error":
			r.logger.Warn("room error", "code", message.Code)
		}
	}
}

func (r *Room) noteMember(id string, here bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.members == nil {
		return
	}
	if here {
		r.members[id] = true
	} else {
		delete(r.members, id)
	}
}

func (r *Room) addPeer(member Member, initiator bool, servers []webrtc.ICEServer) (*Peer, error) {
	r.mu.Lock()
	if existing := r.peers[member.ID]; existing != nil {
		r.mu.Unlock()
		return existing, nil
	}
	peer := &Peer{Member: member, room: r, initiator: initiator}
	r.peers[member.ID] = peer
	r.mu.Unlock()
	if r.config.ForceTunnel {
		// No servers and relay only: the connection never comes up, and the
		// peer goes to the tunnel once the direct grace is over.
		servers = nil
		peer.mu.Lock()
		peer.relayed = true
		peer.forceRelay = true
		peer.mu.Unlock()
	} else if r.config.ForceRelay {
		relay, err := r.relayServers()
		if err != nil {
			r.removePeer(member.ID)
			return nil, err
		}
		servers = relay
		peer.mu.Lock()
		peer.relayed = true
		peer.forceRelay = true
		peer.mu.Unlock()
	}
	if err := peer.open(servers); err != nil {
		r.removePeer(member.ID)
		return nil, err
	}
	if !r.config.NoRelay {
		go peer.watchDirect()
	}
	return peer, nil
}

func (r *Room) removePeer(id string) {
	r.mu.Lock()
	peer := r.peers[id]
	delete(r.peers, id)
	r.mu.Unlock()
	if peer != nil {
		peer.Close()
		r.handler.OnPeerGone(peer)
	}
}

func (r *Room) closeAll() {
	r.mu.Lock()
	peers := r.peers
	r.peers = map[string]*Peer{}
	r.mu.Unlock()
	for _, peer := range peers {
		peer.Close()
		r.handler.OnPeerGone(peer)
	}
}

func (r *Room) peerReady(peer *Peer) { r.handler.OnPeerReady(peer) }

// context: the current session's, nil between sessions.
func (r *Room) context() context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ctx
}

// noteRelayQuota: the service refused the relay or the tunnel for today.
func (r *Room) noteRelayQuota() {
	r.mu.Lock()
	r.relayQuotaAt = time.Now()
	r.mu.Unlock()
}

// peerClosed: a connection closed. A relay rebuild closes the old one on
// purpose; only the current connection's close means the peer is gone.
func (r *Room) peerClosed(peer *Peer, pc *webrtc.PeerConnection) {
	peer.mu.Lock()
	current := peer.pc == pc
	peer.mu.Unlock()
	if current {
		r.removePeer(peer.ID)
	}
}

func (r *Room) signal(to string, data signalData) {
	r.mu.Lock()
	signal, ctx := r.signaling, r.ctx
	r.mu.Unlock()
	if signal == nil || ctx == nil {
		return
	}
	if err := signal.send(ctx, map[string]any{"type": "signal", "to": to, "data": data}); err != nil {
		r.logger.Warn("signal failed", "to", to, "err", err)
	}
}

// RelayQuotaUsed: the relay was refused today (UTC, as the service counts)
// because this network's allowance is used up; a device that needs the
// relay cannot connect until it starts again. Not a connection failure.
func (r *Room) RelayQuotaUsed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.relayQuotaAt.IsZero() && r.relayQuotaAt.UTC().Format("2006-01-02") == time.Now().UTC().Format("2006-01-02")
}

// relayServers fetches relay credentials, reused for 50 minutes (each lasts
// an hour; a network gets a few a day).
func (r *Room) relayServers() ([]webrtc.ICEServer, error) {
	r.mu.Lock()
	if r.relay != nil && time.Since(r.relayAt) < 50*time.Minute {
		servers := r.relay
		r.mu.Unlock()
		return servers, nil
	}
	ctx := r.ctx
	r.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	servers, err := iceServers(ctx, r.config.Origin, true)
	if errors.Is(err, ErrRelayQuota) {
		r.mu.Lock()
		r.relayQuotaAt = time.Now()
		r.mu.Unlock()
	}
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.relay, r.relayAt = servers, time.Now()
	r.relayQuotaAt = time.Time{}
	r.mu.Unlock()
	return servers, nil
}
