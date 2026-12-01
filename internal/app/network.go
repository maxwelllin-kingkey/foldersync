package app

import (
	"context"
	"time"

	"streaming-cdn-sync/internal/netcheck"
	"streaming-cdn-sync/internal/room"
)

// The network is checked when the program starts, every few minutes, when
// this computer's addresses change (another Wi-Fi, a cable, a VPN), and when
// asked (the tray's "check again").
const networkEvery = 5 * time.Minute

// watchNetwork keeps r.network current until ctx ends.
func (r *Runner) watchNetwork(ctx context.Context) {
	addresses := ""
	last := time.Time{}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		now := netcheck.Addresses()
		if now != addresses || time.Since(last) >= networkEvery || r.networkWanted() {
			addresses, last = now, time.Now()
			r.checkNetwork(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-r.networkAsk:
		}
	}
}

func (r *Runner) networkWanted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	wanted := r.networkAgain
	r.networkAgain = false
	return wanted
}

// CheckNetwork asks for a check now (it runs in the background).
func (r *Runner) CheckNetwork() {
	r.mu.Lock()
	r.networkAgain = true
	r.network.Checking = true
	r.mu.Unlock()
	select {
	case r.networkAsk <- struct{}{}:
	default:
	}
}

func (r *Runner) checkNetwork(ctx context.Context) {
	r.mu.Lock()
	r.network.Checking = true
	origin := r.config.Origin
	r.mu.Unlock()
	probe, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result := netcheck.Result{Kind: netcheck.Offline, Checked: time.Now().UnixMilli()}
	if urls, err := room.DiscoveryServers(probe, origin); err == nil {
		result = netcheck.Probe(probe, netcheck.Targets(urls))
	}
	r.mu.Lock()
	changed := r.network.Kind != result.Kind
	r.network = NetworkState{Result: result}
	r.mu.Unlock()
	if changed && r.logger != nil {
		r.logger.Info("network checked", "kind", string(result.Kind))
	}
}

// NetworkState is the last check, and whether one is running.
type NetworkState struct {
	netcheck.Result
	Checking bool `json:"checking,omitempty"`
}
