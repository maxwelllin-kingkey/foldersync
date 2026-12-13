package room

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"time"

	"github.com/coder/websocket"

	"streaming-cdn-sync/internal/pcp"
)

// The tunnel: the last way two apps reach each other, when neither a direct
// path nor the relay does (a network that lets out only HTTPS on 443, or a
// relay allowance used up). Both sides open a WebSocket to the service, which
// pairs the two and passes frames between them (index.ts dropRoomTunnel).
//
// End to end encrypted: each side makes an X25519 key for the other and sends
// its public half in a "tunnel" signal; each connection adds a random salt
// from either side, and the frames are sealed with AES-256-GCM under keys
// derived from the two (one key per direction, a counter as the nonce). The
// service sees frame sizes, nothing else, the same as the relay.
//
// Frames, once opened: one byte of kind, then the content.
const (
	tunnelControl    = 0 // a control packet (text)
	tunnelBulkText   = 1 // a bulk text message
	tunnelBulkBinary = 2 // a bulk binary message
	tunnelAck        = 3 // 8 bytes: everything received so far, for flow control

	// tunnelAckEvery: the receiver says how much it has taken every 1 MiB;
	// the sender holds bulk messages while more than bulkHigh is unacknowledged.
	tunnelAckEvery = 1 << 20
	tunnelSaltSize = 32
)

// relayGrace: a relayed connection not up by then (its own ports blocked)
// falls back to the tunnel.
const relayGrace = 12 * time.Second

// errTunnelClosed: the tunnel is not open (being opened again, or not at all).
var errTunnelClosed = errors.New("room: tunnel not open")

// errConnected: the connection came up after all; the tunnel is not needed.
var errConnected = errors.New("room: connected without the tunnel")

type tunnel struct {
	conn    *websocket.Conn
	ctx     context.Context
	seal    cipher.AEAD
	open    cipher.AEAD
	writeMu sync.Mutex
	sent    uint64 // frames sealed (the nonce counter)
	got     uint64 // frames opened

	flow      sync.Mutex
	unacked   int64 // bulk bytes sent and not yet acknowledged
	taken     uint64 // bulk bytes this side has handed on
	lastAck   uint64 // ... as of the last acknowledgement it sent
	seen      uint64 // bulk bytes the other side has acknowledged
	acked     chan struct{}
	closeOnce sync.Once
}

// tunnelKeys: this side's key for the other, and the other's public key once it has said.
type tunnelKeys struct {
	private *ecdh.PrivateKey
	theirs  []byte
	running bool
}

// startTunnel: this side wants the tunnel (the relay did not come up, or was
// refused). It tells the other side its key; when both have, both connect.
func (p *Peer) startTunnel(why string) {
	p.mu.Lock()
	desktop, closed := p.Desktop, p.closed
	p.mu.Unlock()
	// Only apps tunnel; a web page has no tunnel and stays with the relay.
	if closed || !desktop {
		return
	}
	p.room.logger.Info("trying the tunnel", "peer", p.ID, "why", why)
	p.sendTunnelKey()
	p.maybeRunTunnel()
}

// sendTunnelKey makes this side's key if it has none and sends its public half.
func (p *Peer) sendTunnelKey() {
	p.mu.Lock()
	if p.tunnelKeys.private == nil {
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			p.mu.Unlock()
			return
		}
		p.tunnelKeys.private = key
	}
	public := base64.RawURLEncoding.EncodeToString(p.tunnelKeys.private.PublicKey().Bytes())
	p.mu.Unlock()
	p.room.signal(p.ID, signalData{Kind: "tunnel", Key: public, Client: ClientName})
}

// onTunnelSignal: the other side wants the tunnel and sent its key. A side
// that had not sent its own does now, so both connect.
func (p *Peer) onTunnelSignal(key string) {
	raw, err := base64.RawURLEncoding.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return
	}
	p.mu.Lock()
	changed := !bytes.Equal(p.tunnelKeys.theirs, raw)
	p.tunnelKeys.theirs = raw
	answered := p.tunnelKeys.private != nil
	p.mu.Unlock()
	// The other side started again (a new key): it needs ours again too.
	if !answered || changed {
		p.sendTunnelKey()
	}
	p.maybeRunTunnel()
}

func (p *Peer) maybeRunTunnel() {
	p.mu.Lock()
	ready := p.tunnelKeys.private != nil && p.tunnelKeys.theirs != nil && !p.tunnelKeys.running && !p.closed
	if ready {
		p.tunnelKeys.running = true
	}
	p.mu.Unlock()
	if ready {
		go p.runTunnel()
	}
}

// runTunnel keeps the tunnel open while the peer lasts: a tunnel closes when
// it has carried its share (the service's limit) or the network drops, and
// opens again.
func (p *Peer) runTunnel() {
	defer func() {
		p.mu.Lock()
		p.tunnelKeys.running = false
		p.mu.Unlock()
	}()
	backoff := 2 * time.Second
	for {
		p.mu.Lock()
		closed := p.closed
		p.mu.Unlock()
		ctx := p.room.context()
		if closed || ctx == nil || ctx.Err() != nil {
			return
		}
		if p.channelsOpen() {
			return
		}
		started := time.Now()
		err := p.tunnelOnce(ctx)
		p.mu.Lock()
		p.tunnel = nil
		closed = p.closed
		p.mu.Unlock()
		if closed || ctx.Err() != nil || errors.Is(err, errConnected) {
			return
		}
		wait := backoff
		if errors.Is(err, ErrRelayQuota) {
			p.room.noteRelayQuota()
			wait = 10 * time.Minute
		} else if time.Since(started) > time.Minute {
			backoff = 2 * time.Second
			wait = backoff
		} else if backoff < time.Minute {
			backoff *= 2
		}
		p.room.logger.Info("tunnel closed", "peer", p.ID, "err", err, "again in", wait)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// tunnelPair names the pair (the same from either side) and this side's place in it.
func tunnelPair(self, other string) (pair string, first bool) {
	ids := []string{self, other}
	sort.Strings(ids)
	sum := sha256.Sum256([]byte("foldersync tunnel\x00" + ids[0] + "\x00" + ids[1]))
	return base64.RawURLEncoding.EncodeToString(sum[:])[:32], ids[0] == self
}

func (p *Peer) tunnelOnce(ctx context.Context) error {
	self := p.room.Self().ID
	if self == "" {
		return errors.New("room: not in the room yet")
	}
	pair, first := tunnelPair(self, p.ID)
	base, err := url.Parse(p.room.config.Origin)
	if err != nil {
		return err
	}
	scheme := "wss"
	if base.Scheme == "http" {
		scheme = "ws"
	}
	target := url.URL{Scheme: scheme, Host: base.Host, Path: "/api/drop/rooms/" + p.room.config.Room + "/tunnel"}
	query := target.Query()
	query.Set("pair", pair)
	query.Set("side", self)
	target.RawQuery = query.Encode()
	dialCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	conn, response, err := websocket.Dial(dialCtx, target.String(), &websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{p.room.config.Origin}}})
	cancel()
	if err != nil {
		if response != nil && response.StatusCode == http.StatusTooManyRequests {
			var refused struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if response.Body != nil && json.NewDecoder(response.Body).Decode(&refused) == nil && refused.Error.Code == "relay_quota_exceeded" {
				return ErrRelayQuota
			}
		}
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	tunnelCtx, stop := context.WithCancel(ctx)
	defer stop()

	// The other side may come later: the service says "paired" when both are here.
	waitCtx, cancelWait := context.WithTimeout(tunnelCtx, 90*time.Second)
	for {
		kind, data, err := conn.Read(waitCtx)
		if err != nil {
			cancelWait()
			return fmt.Errorf("room: waiting for the other side: %w", err)
		}
		if kind == websocket.MessageText && string(data) == "paired" {
			break
		}
	}
	cancelWait()

	// Each side's salt, then the keys.
	salt := make([]byte, tunnelSaltSize)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	if err := conn.Write(tunnelCtx, websocket.MessageBinary, salt); err != nil {
		return err
	}
	var theirSalt []byte
	saltCtx, cancelSalt := context.WithTimeout(tunnelCtx, 30*time.Second)
	for theirSalt == nil {
		kind, data, err := conn.Read(saltCtx)
		if err != nil {
			cancelSalt()
			return err
		}
		if kind == websocket.MessageBinary && len(data) == tunnelSaltSize {
			theirSalt = data
		}
	}
	cancelSalt()
	p.mu.Lock()
	private, theirs := p.tunnelKeys.private, p.tunnelKeys.theirs
	p.mu.Unlock()
	public, err := ecdh.X25519().NewPublicKey(theirs)
	if err != nil {
		return err
	}
	secret, err := private.ECDH(public)
	if err != nil {
		return err
	}
	firstSalt, secondSalt := salt, theirSalt
	if !first {
		firstSalt, secondSalt = theirSalt, salt
	}
	keys, err := hkdf.Key(sha256.New, secret, append(append([]byte{}, firstSalt...), secondSalt...), "foldersync tunnel 1", 64)
	if err != nil {
		return err
	}
	sealKey, openKey := keys[:32], keys[32:]
	if !first {
		sealKey, openKey = openKey, sealKey
	}
	seal, err := gcm(sealKey)
	if err != nil {
		return err
	}
	open, err := gcm(openKey)
	if err != nil {
		return err
	}
	t := &tunnel{conn: conn, ctx: tunnelCtx, seal: seal, open: open, acked: make(chan struct{}, 1)}

	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-tunnelCtx.Done():
				return
			case <-ticker.C:
				t.writeMu.Lock()
				_ = conn.Write(tunnelCtx, websocket.MessageText, []byte("ping"))
				t.writeMu.Unlock()
			}
		}
	}()

	// Both sides check: a side whose channels opened meanwhile leaves, and the
	// other's tunnel closes with it (and stays closed once its channels open).
	if p.channelsOpen() {
		return errConnected
	}
	p.mu.Lock()
	p.tunnel = t
	p.relayed = true
	p.mu.Unlock()
	p.room.logger.Info("tunnel open", "peer", p.ID, "name", p.Name)
	if err := t.send(tunnelControl, mustJSON(Hello{T: "hello", Protocol: pcp.Protocol, V: pcp.Version, App: pcp.App, Caps: p.room.config.Caps})); err != nil {
		return err
	}

	for {
		kind, data, err := conn.Read(tunnelCtx)
		if err != nil {
			return err
		}
		if kind != websocket.MessageBinary {
			continue // "pong", or "paired" again
		}
		frame, err := t.unseal(data)
		if err != nil {
			return err
		}
		if len(frame) == 0 {
			continue
		}
		body := frame[1:]
		switch frame[0] {
		case tunnelControl:
			p.onControlMessage(body)
		case tunnelBulkText, tunnelBulkBinary:
			p.room.handler.OnBulk(p, frame[0] == tunnelBulkText, body)
			t.took(len(body))
		case tunnelAck:
			if len(body) == 8 {
				t.onAck(binary.BigEndian.Uint64(body))
			}
		}
	}
}

func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func mustJSON(value any) []byte {
	data, _ := json.Marshal(value)
	return data
}

func nonce(counter uint64) []byte {
	value := make([]byte, 12)
	binary.BigEndian.PutUint64(value[4:], counter)
	return value
}

// send seals one frame and writes it; frames go out in nonce order.
func (t *tunnel) send(kind byte, content []byte) error {
	plain := make([]byte, 1+len(content))
	plain[0] = kind
	copy(plain[1:], content)
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	sealed := t.seal.Seal(nil, nonce(t.sent), plain, nil)
	t.sent++
	writeCtx, cancel := context.WithTimeout(t.ctx, 60*time.Second)
	defer cancel()
	return t.conn.Write(writeCtx, websocket.MessageBinary, sealed)
}

// close ends this connection of the tunnel (the peer is gone).
func (t *tunnel) close() { _ = t.conn.Close(websocket.StatusNormalClosure, "") }

func (t *tunnel) unseal(data []byte) ([]byte, error) {
	plain, err := t.open.Open(nil, nonce(t.got), data, nil)
	if err != nil {
		return nil, errors.New("room: a tunnel frame did not open")
	}
	t.got++
	return plain, nil
}

// sendBulk waits while too much is unacknowledged, as the bulk channel does (§8.2).
func (t *tunnel) sendBulk(ctx context.Context, kind byte, content []byte) error {
	for {
		t.flow.Lock()
		unacked := t.unacked
		t.flow.Unlock()
		if unacked <= bulkHigh {
			break
		}
		select {
		case <-t.acked:
		case <-ctx.Done():
			return ctx.Err()
		case <-t.ctx.Done():
			return errTunnelClosed
		case <-time.After(5 * time.Second):
		}
	}
	t.flow.Lock()
	t.unacked += int64(len(content))
	t.flow.Unlock()
	return t.send(kind, content)
}

// took: bulk bytes handed on; every 1 MiB the other side hears how much.
func (t *tunnel) took(n int) {
	t.flow.Lock()
	t.taken += uint64(n)
	due := t.taken-t.lastAck >= tunnelAckEvery
	total := t.taken
	if due {
		t.lastAck = total
	}
	t.flow.Unlock()
	if due {
		var count [8]byte
		binary.BigEndian.PutUint64(count[:], total)
		go func() { _ = t.send(tunnelAck, count[:]) }()
	}
}

// onAck: the other side has taken total bulk bytes in all; acknowledgements
// lag by up to 1 MiB, which the 4 MiB window allows for.
func (t *tunnel) onAck(total uint64) {
	t.flow.Lock()
	if total > t.seen {
		t.unacked -= int64(total - t.seen)
		t.seen = total
	}
	t.flow.Unlock()
	select {
	case t.acked <- struct{}{}:
	default:
	}
}

// currentTunnel: the open tunnel, or nil.
func (p *Peer) currentTunnel() *tunnel {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tunnel
}
