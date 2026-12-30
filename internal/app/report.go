package app

import (
	"strings"

	"streaming-cdn-sync/internal/lang"
	"streaming-cdn-sync/internal/netcheck"
	"streaming-cdn-sync/internal/room"
)

// RelayQuotaText: the relay was refused because this network's daily count
// of relay credentials is used up, which is not a connection failure.
func RelayQuotaText() string { return lang.T("relay_quota", lang.ResetTime()) }

// NetworkText says what the network allows.
func NetworkText(network NetworkState) string {
	kind := "net_offline"
	switch {
	case network.Checked == 0:
		kind = "net_checking"
	case network.Kind == netcheck.Direct:
		kind = "net_direct"
	case network.Kind == netcheck.Restricted:
		kind = "net_restricted"
	case network.Kind == netcheck.Blocked:
		kind = "net_blocked"
	}
	return lang.T("network_now", lang.T(kind))
}

// ConnectionReport puts a full check into words (the settings page does the same).
func ConnectionReport(network NetworkState) string {
	routes := network.Routes
	if routes == nil {
		return lang.T("check_unfinished")
	}
	word := func(value string) string {
		switch value {
		case room.RouteOK:
			return lang.T("route_ok")
		case room.RouteQuota:
			return lang.T("route_quota")
		case room.RouteUnavailable:
			return lang.T("route_unavailable")
		default:
			return lang.T("route_blocked")
		}
	}
	direct := lang.T("route_blocked")
	switch network.Kind {
	case netcheck.Direct:
		direct = lang.T("route_ok")
	case netcheck.Restricted:
		direct = lang.T("route_limited")
	}
	relayOK := false
	for _, route := range []string{routes.RelayUDP, routes.RelayUDP443, routes.RelayUDP53, routes.RelayTCP, routes.RelayHTTP} {
		relayOK = relayOK || route == room.RouteOK
	}
	var verdict string
	switch {
	case routes.Site != room.RouteOK:
		verdict = lang.T("verdict_no_site")
	case network.Kind == netcheck.Direct || network.Kind == netcheck.Restricted:
		verdict = lang.T("verdict_direct")
	case relayOK:
		verdict = lang.T("verdict_relay")
	case routes.RelayUDP == room.RouteQuota:
		verdict = lang.T("verdict_quota", lang.ResetTime())
	default:
		verdict = lang.T("verdict_none")
	}
	relay := func(way string) string { return lang.T("route_relay", way) }
	lines := [][2]string{
		{lang.T("route_site"), word(routes.Site)},
		{lang.T("route_direct"), direct},
		{relay("UDP 3478"), word(routes.RelayUDP)},
		{relay("UDP 443"), word(routes.RelayUDP443)},
		{relay("UDP 53"), word(routes.RelayUDP53)},
		{relay("TCP 3478"), word(routes.RelayTCP)},
		{relay("TCP 80"), word(routes.RelayHTTP)},
	}
	var text strings.Builder
	for _, line := range lines {
		text.WriteString(lang.T("pair", line[0], line[1]) + "\n")
	}
	return text.String() + "\n" + verdict
}
