package room

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"

	"streaming-cdn-sync/internal/pcp"
)

const (
	// directGrace: a connection not up by then falls back to the relay (§5.1).
	directGrace = 6 * time.Second
	// bulkHigh / bulkLow: the bulk channel pauses above 4 MiB queued and resumes below 1 MiB (§8.2).
	bulkHigh = 4 << 20
	bulkLow  = 1 << 20
	// maxEarly: control packets kept until the other side's hello.
	maxEarly = 64
)

// Hello is a member's handshake (§6.2).
type Hello struct {
	T        string   `json:"t"`
	Protocol string   `json:"protocol"`
	V        int      `json:"v"`
	App      string   `json:"app"`
	Caps     []string `json:"caps"`
}

// Peer is the connection to one other member.
type Peer struct {
	Member
	// Desktop: the other side is a desktop sync member (it said so in its signals).
	Desktop bool
	// Hello is what the other side announced, nil until it has.
	Hello *Hello

	room       *Room
	initiator  bool
	pc         *webrtc.PeerConnection
	control    *webrtc.DataChannel
	bulk       *webrtc.DataChannel
	relayed    bool
	forceRelay bool
	queued     []webrtc.ICECandidateInit

	// negotiate: a relay rebuild and the other side's descriptions and
	// candidates take turns, so an offer for the rebuilt connection is never
	// answered by the one being replaced.
	negotiate sync.Mutex
	mu        sync.Mutex
	drained   chan struct{}
	closed    bool
	ready     bool
	readyOnce sync.Once
	// early: control packets that came before the other side's hello.
	early [][]byte
	// The tunnel (tunnel.go): open, and the keys for it.
	tunnel     *tunnel
	tunnelKeys tunnelKeys
}

// HasCap: the other side announced cap in its hello.
func (p *Peer) HasCap(capability string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Hello == nil {
		return false
	}
	for _, have := range p.Hello.Caps {
		if have == capability {
			return true
		}
	}
	return false
}

// Relayed: the connection runs through the relay rather than directly.
func (p *Peer) Relayed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.relayed
}

// SendControl sends one control packet (§6).
func (p *Peer) SendControl(packet any) error {
	data, err := json.Marshal(packet)
	if err != nil {
		return err
	}
	if len(data) > pcp.MaxControl {
		return errors.New("room: control packet too large")
	}
	if t := p.currentTunnel(); t != nil {
		return t.send(tunnelControl, data)
	}
	p.mu.Lock()
	control := p.control
	p.mu.Unlock()
	if control == nil || control.ReadyState() != webrtc.DataChannelStateOpen {
		return errors.New("room: control channel not open")
	}
	return control.SendText(string(data))
}

// SendBulkText / SendBulk send on the bulk channel, waiting while more than
// 4 MiB is queued (§8.2).
func (p *Peer) SendBulkText(ctx context.Context, text string) error {
	if t := p.currentTunnel(); t != nil {
		return t.sendBulk(ctx, tunnelBulkText, []byte(text))
	}
	return p.sendBulk(ctx, func(channel *webrtc.DataChannel) error { return channel.SendText(text) })
}

func (p *Peer) SendBulk(ctx context.Context, data []byte) error {
	if t := p.currentTunnel(); t != nil {
		return t.sendBulk(ctx, tunnelBulkBinary, data)
	}
	return p.sendBulk(ctx, func(channel *webrtc.DataChannel) error { return channel.Send(data) })
}

func (p *Peer) sendBulk(ctx context.Context, send func(*webrtc.DataChannel) error) error {
	for {
		p.mu.Lock()
		bulk, drained := p.bulk, p.drained
		p.mu.Unlock()
		if bulk == nil || bulk.ReadyState() != webrtc.DataChannelStateOpen {
			return errors.New("room: bulk channel not open")
		}
		if bulk.BufferedAmount() <= bulkHigh {
			return send(bulk)
		}
		select {
		case <-drained:
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

// Close ends the connection.
func (p *Peer) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	pc, t := p.pc, p.tunnel
	p.mu.Unlock()
	if t != nil {
		t.close()
	}
	if pc != nil {
		_ = pc.Close()
	}
}

// open builds the peer connection with the given servers and its two
// negotiated channels (§5.2). A relay fallback between two desktops calls it
// again with relay servers: the old connection is closed first.
func (p *Peer) open(servers []webrtc.ICEServer) error {
	config := webrtc.Configuration{ICEServers: servers}
	p.mu.Lock()
	if p.forceRelay {
		config.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	p.mu.Unlock()
	pc, err := p.room.api.NewPeerConnection(config)
	if err != nil {
		return err
	}
	negotiated, ordered := true, true
	controlID, bulkID := uint16(pcp.ControlChannel), uint16(pcp.BulkChannel)
	control, err := pc.CreateDataChannel("chat", &webrtc.DataChannelInit{Negotiated: &negotiated, ID: &controlID, Ordered: &ordered})
	if err != nil {
		_ = pc.Close()
		return err
	}
	bulk, err := pc.CreateDataChannel("file", &webrtc.DataChannelInit{Negotiated: &negotiated, ID: &bulkID, Ordered: &ordered})
	if err != nil {
		_ = pc.Close()
		return err
	}
	drained := make(chan struct{}, 1)
	bulk.SetBufferedAmountLowThreshold(bulkLow)
	bulk.OnBufferedAmountLow(func() {
		select {
		case drained <- struct{}{}:
		default:
		}
	})
	p.mu.Lock()
	old := p.pc
	p.pc, p.control, p.bulk, p.drained = pc, control, bulk, drained
	p.queued = nil
	p.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}

	// The hello goes before anything else: OnOpen runs beside the reading, so
	// the other side's hello can be read, and answered with this side's
	// folders, before OnOpen's turn comes.
	var hello sync.Once
	sayHello := func() {
		hello.Do(func() {
			data := mustJSON(Hello{T: "hello", Protocol: pcp.Protocol, V: pcp.Version, App: pcp.App, Caps: p.room.config.Caps})
			_ = control.SendText(string(data))
		})
	}
	control.OnOpen(sayHello)
	control.OnMessage(func(message webrtc.DataChannelMessage) {
		sayHello()
		if message.IsString {
			p.onControlMessage(message.Data)
		}
	})
	bulk.OnMessage(func(message webrtc.DataChannelMessage) {
		p.room.handler.OnBulk(p, message.IsString, message.Data)
	})
	pc.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		if candidate == nil {
			return
		}
		init := candidate.ToJSON()
		p.room.signal(p.ID, signalData{Kind: "candidate", Candidate: &init, Client: ClientName})
	})
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		p.room.logger.Debug("peer connection", "peer", p.ID, "name", p.Name, "state", state.String(), "desktop", p.Desktop)
		switch state {
		case webrtc.PeerConnectionStateConnected:
			p.noteRoute()
		case webrtc.PeerConnectionStateFailed:
			p.fallBack()
		case webrtc.PeerConnectionStateClosed:
			p.room.peerClosed(p, pc)
		}
	})
	return nil
}

// onControlMessage: a control packet, from the control channel or the tunnel.
func (p *Peer) onControlMessage(data []byte) {
	if len(data) > pcp.MaxControlReceive {
		return
	}
	var head struct {
		T string `json:"t"`
	}
	if json.Unmarshal(data, &head) != nil {
		return
	}
	if head.T == "hello" {
		var hello Hello
		if json.Unmarshal(data, &hello) != nil || hello.Protocol != pcp.Protocol || len(hello.Caps) > 32 {
			return
		}
		p.mu.Lock()
		p.Hello = &hello
		early := p.early
		p.early = nil
		p.mu.Unlock()
		p.readyOnce.Do(func() { p.room.peerReady(p) })
		for _, packet := range early {
			p.onControlMessage(packet)
		}
		return
	}
	// Versions up to 0.10.2 can send their folders just before their hello:
	// kept until it comes. Dropped, the other side's files were never asked
	// for, although both sides showed as connected.
	p.mu.Lock()
	if p.Hello == nil {
		if len(p.early) < maxEarly {
			p.early = append(p.early, append([]byte(nil), data...))
		}
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	p.room.handler.OnControl(p, head.T, data)
}

func (p *Peer) noteRoute() {
	p.mu.Lock()
	pc := p.pc
	p.mu.Unlock()
	if pc == nil || pc.SCTP() == nil || pc.SCTP().Transport() == nil || pc.SCTP().Transport().ICETransport() == nil {
		return
	}
	pair, err := pc.SCTP().Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || pair == nil {
		return
	}
	p.mu.Lock()
	p.relayed = pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote.Typ == webrtc.ICECandidateTypeRelay || p.room.config.AssumeRelayed
	p.mu.Unlock()
}

// offer starts the connection from this side (the newcomer offers, §4.4).
func (p *Peer) offer() error {
	p.mu.Lock()
	pc := p.pc
	p.mu.Unlock()
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		return err
	}
	p.room.signal(p.ID, signalData{Kind: "description", Description: pc.LocalDescription(), Client: ClientName})
	return nil
}

func (p *Peer) onSignal(data signalData) {
	if data.Client == ClientName {
		p.mu.Lock()
		p.Desktop = true
		p.mu.Unlock()
	}
	if data.Kind == "tunnel" {
		p.onTunnelSignal(data.Key)
		return
	}
	if data.Kind == "relay" {
		// Either side may fall back first: whichever does, the side that
		// offered at the start offers again on the rebuilt connection.
		if data.Fresh {
			p.rebuildWithRelay(p.initiator)
		}
		return
	}
	p.negotiate.Lock()
	defer p.negotiate.Unlock()
	p.mu.Lock()
	pc := p.pc
	p.mu.Unlock()
	switch data.Kind {
	case "description":
		if data.Description == nil {
			return
		}
		if err := pc.SetRemoteDescription(*data.Description); err != nil {
			return
		}
		p.mu.Lock()
		queued := p.queued
		p.queued = nil
		p.mu.Unlock()
		for _, candidate := range queued {
			_ = pc.AddICECandidate(candidate)
		}
		if data.Description.Type == webrtc.SDPTypeOffer {
			answer, err := pc.CreateAnswer(nil)
			if err != nil || pc.SetLocalDescription(answer) != nil {
				return
			}
			p.room.signal(p.ID, signalData{Kind: "description", Description: pc.LocalDescription(), Client: ClientName})
		}
	case "candidate":
		if data.Candidate == nil {
			return
		}
		if pc.RemoteDescription() == nil {
			p.mu.Lock()
			p.queued = append(p.queued, *data.Candidate)
			p.mu.Unlock()
			return
		}
		_ = pc.AddICECandidate(*data.Candidate)
	}
}

// watchDirect falls back to the relay if the direct attempt is not up in time.
func (p *Peer) watchDirect() {
	time.Sleep(directGrace)
	if p.room.config.ForceTunnel {
		p.startTunnel("FOLDERSYNC_FORCE_TUNNEL")
		return
	}
	p.mu.Lock()
	pc, closed, relayed := p.pc, p.closed, p.relayed
	p.mu.Unlock()
	if closed || relayed || pc == nil || pc.ConnectionState() == webrtc.PeerConnectionStateConnected {
		return
	}
	p.fallBack()
}

// fallBack: between two desktops, both rebuild the connection with relay
// servers (pion cannot add relay servers to a running connection). With a
// web member, the web side does what PCP/1 §5.1 says (relay servers and an
// ICE restart) when told "relay", and this side answers its new offer.
func (p *Peer) fallBack() {
	p.mu.Lock()
	desktop, closed, relayed := p.Desktop, p.closed, p.relayed
	p.mu.Unlock()
	if closed {
		return
	}
	// The relay did not come up either: the tunnel is what is left.
	if relayed {
		p.startTunnel("the relay did not connect")
		return
	}
	p.room.logger.Info("direct connection did not come up; trying the relay", "peer", p.ID, "desktop", desktop)
	if desktop {
		p.room.signal(p.ID, signalData{Kind: "relay", Fresh: true, Client: ClientName})
		p.rebuildWithRelay(p.initiator)
		return
	}
	p.room.signal(p.ID, signalData{Kind: "relay", Client: ClientName})
	// The web side adds its relay addresses when told; an ICE restart from
	// here, as the offering side, makes the connection try them.
	if p.initiator {
		p.mu.Lock()
		pc := p.pc
		p.mu.Unlock()
		if pc == nil {
			return
		}
		time.Sleep(time.Second) // let the other side fetch its relay credentials first
		offer, err := pc.CreateOffer(&webrtc.OfferOptions{ICERestart: true})
		if err != nil || pc.SetLocalDescription(offer) != nil {
			return
		}
		p.room.signal(p.ID, signalData{Kind: "description", Description: pc.LocalDescription(), Client: ClientName})
	}
}

func (p *Peer) rebuildWithRelay(offer bool) {
	p.mu.Lock()
	if p.relayed || p.closed {
		p.mu.Unlock()
		return
	}
	p.relayed = true
	p.mu.Unlock()
	p.negotiate.Lock()
	defer p.negotiate.Unlock()
	servers, err := p.room.relayServers()
	if err != nil {
		p.room.logger.Warn("relay credentials unavailable", "err", err)
		// The first connection may still come up late; if not, the tunnel.
		go p.watchRelay()
		return
	}
	if err := p.open(servers); err != nil {
		return
	}
	if offer {
		_ = p.offer()
	}
	go p.watchRelay()
}

// watchRelay: a relayed connection not up in time (the relay's ports blocked
// as well) falls back to the tunnel.
func (p *Peer) watchRelay() {
	time.Sleep(relayGrace)
	p.mu.Lock()
	closed, t := p.closed, p.tunnel
	p.mu.Unlock()
	if closed || t != nil || p.channelsOpen() {
		return
	}
	p.startTunnel("the relay did not connect")
}

// channelsOpen: the connection's control channel is open, so it carries
// everything; the tunnel is used only while it is not (a transfer never
// switches between the two half way).
func (p *Peer) channelsOpen() bool {
	p.mu.Lock()
	control := p.control
	p.mu.Unlock()
	return control != nil && control.ReadyState() == webrtc.DataChannelStateOpen
}
