package app

import (
	"strings"

	"streaming-cdn-sync/internal/netcheck"
	"streaming-cdn-sync/internal/room"
)

// RelayQuotaText: the relay was refused because this network's daily count
// of relay credentials is used up, which is not a connection failure.
const RelayQuotaText = "中繼：今天這個網路的使用次數已用完（不是連線故障，台灣時間早上 8 點重置）"

// ConnectionReport puts a full check into words.
func ConnectionReport(network NetworkState) string {
	routes := network.Routes
	if routes == nil {
		return "檢查沒有完成，請稍後再試一次。"
	}
	word := func(value string) string {
		switch value {
		case room.RouteOK:
			return "可以"
		case room.RouteQuota:
			return "沒有測（今天這個網路的中繼次數已用完，不是被擋）"
		case room.RouteUnavailable:
			return "暫時無法使用"
		default:
			return "被擋"
		}
	}
	direct := "被擋"
	switch network.Kind {
	case netcheck.Direct:
		direct = "可以"
	case netcheck.Restricted:
		direct = "受限（對方網路也受限時要經由中繼）"
	}
	relayOK := false
	for _, route := range []string{routes.RelayUDP, routes.RelayUDP443, routes.RelayUDP53, routes.RelayTCP, routes.RelayHTTP} {
		relayOK = relayOK || route == room.RouteOK
	}
	var verdict string
	switch {
	case routes.Site != room.RouteOK:
		verdict = "這台電腦連不到我們的網站，請確認網路連線，或這個網路是否封鎖了本站。"
	case network.Kind == netcheck.Direct || network.Kind == netcheck.Restricted:
		verdict = "這個網路可以直連。如果還是連不上，問題比較可能在房間裡的另一端。"
	case relayOK:
		verdict = "這個網路擋住了直連，但中繼可以用，應該能透過中繼連上房間。"
	case routes.RelayUDP == room.RouteQuota:
		verdict = "直連被擋，需要經由中繼；但今天這個網路取得中繼的次數已經用完，所以中繼沒有測。這不是網路故障，台灣時間早上 8 點重置後就能經由中繼連上。"
	default:
		verdict = "這個網路只允許一般網頁連線，直連和目前的中繼方式都被擋住，所以連不上房間裡的其他成員。"
	}
	return strings.Join([]string{
		"網站連線（HTTPS）：" + word(routes.Site),
		"直連（UDP）：" + direct,
		"中繼（UDP 3478）：" + word(routes.RelayUDP),
		"中繼（UDP 443）：" + word(routes.RelayUDP443),
		"中繼（UDP 53）：" + word(routes.RelayUDP53),
		"中繼（TCP 3478）：" + word(routes.RelayTCP),
		"中繼（TCP 80）：" + word(routes.RelayHTTP),
		"",
		verdict,
	}, "\n")
}
