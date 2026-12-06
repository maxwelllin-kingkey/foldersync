package room

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

// Route results of CheckRoutes.
const (
	RouteOK          = "ok"
	RouteBlocked     = "blocked"
	RouteQuota       = "quota"       // the relay allowance of this network is used up today
	RouteUnavailable = "unavailable" // the service gave no relay
)

// Routes is what CheckRoutes found: the site (its HTTPS API), and each
// relay route on its own (UDP 3478, UDP 443, UDP 53, TCP 3478, TCP 80).
type Routes struct {
	Site        string `json:"site"`
	RelayUDP    string `json:"relayUdp"`
	RelayUDP443 string `json:"relayUdp443,omitempty"`
	RelayUDP53  string `json:"relayUdp53,omitempty"`
	RelayTCP    string `json:"relayTcp"`
	RelayHTTP   string `json:"relayHttp"`
}

// CheckRoutes tries what a connection to the room can go through, as the
// web page's connection check does (connection-check.html): the site, then
// a relay allocation over each route alone. It asks for one relay
// credential, out of this network's daily allowance, so it runs only when
// someone asks for it.
func CheckRoutes(ctx context.Context, origin string) Routes {
	origin = strings.TrimRight(origin, "/")
	result := Routes{Site: RouteBlocked, RelayUDP: RouteUnavailable, RelayUDP443: RouteUnavailable, RelayUDP53: RouteUnavailable, RelayTCP: RouteUnavailable, RelayHTTP: RouteUnavailable}
	client := &http.Client{Timeout: 15 * time.Second}
	if request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/drop/ice", nil); err == nil {
		if response, err := client.Do(request); err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				result.Site = RouteOK
			}
		}
	}
	if result.Site != RouteOK {
		return result
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/drop/relay", nil)
	if err != nil {
		return result
	}
	response, err := client.Do(request)
	if err != nil {
		return result
	}
	defer response.Body.Close()
	var body struct {
		IceServers []webrtc.ICEServer `json:"iceServers"`
		Error      struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.NewDecoder(response.Body).Decode(&body)
	if response.StatusCode == http.StatusTooManyRequests && body.Error.Code == "relay_quota_exceeded" {
		result.RelayUDP, result.RelayUDP443, result.RelayUDP53, result.RelayTCP, result.RelayHTTP = RouteQuota, RouteQuota, RouteQuota, RouteQuota, RouteQuota
		return result
	}
	body.IceServers = withPort53(body.IceServers)
	var relay *webrtc.ICEServer
	for index := range body.IceServers {
		if body.IceServers[index].Username != "" {
			relay = &body.IceServers[index]
			break
		}
	}
	if response.StatusCode != http.StatusOK || relay == nil {
		return result
	}
	pick := func(match func(string) bool) string {
		for _, url := range relay.URLs {
			if match(url) {
				return url
			}
		}
		return ""
	}
	routes := []struct {
		url    string
		result *string
	}{
		{pick(func(url string) bool { return strings.Contains(url, ":3478?transport=udp") }), &result.RelayUDP},
		{pick(func(url string) bool { return strings.Contains(url, ":443?transport=udp") }), &result.RelayUDP443},
		{pick(func(url string) bool { return strings.Contains(url, ":53?transport=udp") }), &result.RelayUDP53},
		{pick(func(url string) bool { return strings.Contains(url, ":3478?transport=tcp") }), &result.RelayTCP},
		{pick(func(url string) bool { return strings.Contains(url, ":80?transport=tcp") }), &result.RelayHTTP},
	}
	var wait sync.WaitGroup
	for _, route := range routes {
		if route.url == "" {
			continue
		}
		wait.Add(1)
		go func(url string, out *string) {
			defer wait.Done()
			server := webrtc.ICEServer{URLs: []string{url}, Username: relay.Username, Credential: relay.Credential}
			if relayAllocates(ctx, server) {
				*out = RouteOK
			} else {
				*out = RouteBlocked
			}
		}(route.url, route.result)
	}
	wait.Wait()
	return result
}

// relayAllocates gathers candidates through one relay route only and says
// whether a relay candidate came back (the route reached the relay and
// the relay gave this computer an address).
func relayAllocates(ctx context.Context, server webrtc.ICEServer) bool {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{ICEServers: []webrtc.ICEServer{server}, ICETransportPolicy: webrtc.ICETransportPolicyRelay})
	if err != nil {
		return false
	}
	defer pc.Close()
	found := make(chan bool, 1)
	pc.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		if candidate != nil && candidate.Typ != webrtc.ICECandidateTypeRelay {
			return
		}
		select {
		case found <- candidate != nil: // a relay candidate, or the end of gathering without one
		default:
		}
	})
	if _, err := pc.CreateDataChannel("check", nil); err != nil {
		return false
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil || pc.SetLocalDescription(offer) != nil {
		return false
	}
	select {
	case ok := <-found:
		return ok
	case <-ctx.Done():
		return false
	}
}
