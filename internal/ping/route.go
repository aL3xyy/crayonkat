package ping

import "net/netip"

// tableRoute is a route as Windows lists it.
type tableRoute struct {
	adapter uint32
	router  netip.Addr // Not valid without a router, like a tunnel's.
	metric  uint32     // The route's and its adapter's together. Windows takes the lowest.
	up      bool       // Its adapter is connected.
	all     bool       // For every address, 0.0.0.0/0.
}

// beneath picks the way a tunnel's own packets leave: through a router, the
// lowest metric first, like Windows does. That router is the one at home. It
// skips the tunnel itself, which has no router. A route for every address
// comes first. Some VPNs take that one away and only keep a route to their
// own server. ok is false if there's none, like when the WiFi is gone.
func beneath(routes []tableRoute) (best tableRoute, ok bool) {
	for _, r := range routes {
		if !r.up || !r.router.IsValid() || r.router.IsUnspecified() {
			continue
		}
		if !ok || r.all && !best.all || r.all == best.all && r.metric < best.metric {
			best, ok = r, true
		}
	}
	return best, ok
}
