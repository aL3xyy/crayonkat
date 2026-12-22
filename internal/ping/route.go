package ping

import "net/netip"

// tableRoute is a route as Windows lists it.
type tableRoute struct {
	adapter uint32
	router  netip.Addr // Not valid without a router, like with some tunnels.
	metric  uint32     // The route's and its adapter's together. Windows takes the lowest.
	up      bool       // Its adapter is connected.
	all     bool       // For every address, 0.0.0.0/0.
	tunnel  bool       // Its adapter is a tunnel, so its router isn't the one at home.
}

// beneath picks the way a tunnel's own packets leave: through a router, the
// lowest metric first, like Windows does. That router is the one at home. It
// skips the tunnel itself, also when that names a router: Cloudflare's says
// 192.0.2.1, which only exists inside it. A route for every address comes
// first. Some VPNs take that one away and only keep a route to their own
// server.
//
// A connection this computer dials itself, like PPPoE, has a route for every
// address without a router. That's a way out too, with no router to measure.
// ok is false if there's none at all, like when the WiFi is gone.
func beneath(routes []tableRoute) (best tableRoute, ok bool) {
	for _, r := range routes {
		if r.router.IsUnspecified() {
			r.router = netip.Addr{}
		}
		if !r.up || r.tunnel || !r.router.IsValid() && !r.all {
			continue
		}
		if !ok || r.all && !best.all || r.all == best.all && r.metric < best.metric {
			best, ok = r, true
		}
	}
	return best, ok
}
