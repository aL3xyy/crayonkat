package connection

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
)

// This file measures the way to the provider: the ping to a router that surely
// belongs to it. A speed test often stops there too. When this one is fast and
// the internet is slow, the trouble is behind it.

const (
	nearFirst  = 2 // The first router is the one at home.
	nearLast   = 12
	nearEvery  = 5   // Seconds between pings once it's found.
	nearAgain  = 600 // Seconds until the next search if there's none.
	nearSoon   = 60  // The same if nobody answered, like in an outage.
	nearKept   = 12
	nearEnough = 3 // Pings it takes for a number.
	nearLost   = 6 // This many in a row, and it's searched again.
)

// near finds that router and remembers its pings. It sends at most one packet a
// second, always on the way to the same address.
type near struct {
	at      uint8 // How many routers away it is, 0 while searching.
	private bool  // It has a private address.

	next   uint8 // The one asked next in a search.
	again  bool  // next stayed silent once.
	inside uint8 // The last one with a private address so far.
	rest   int64 // No search before this second.

	pings []time.Duration
	lost  int
}

// ask says which router gets a ping in this second, 0 for none.
func (n *near) ask(second int64) uint8 {
	switch {
	case n.at != 0:
		if len(n.pings) >= nearEnough && second%nearEvery != 0 {
			return 0
		}
		return n.at
	case second < n.rest:
		return 0
	}
	n.next = max(n.next, nearFirst)
	return n.next
}

// heard takes what came back from the router that ask named.
func (n *near) heard(second int64, r ping.Reply, err error) {
	answered := err == nil
	if n.at != 0 {
		switch {
		case !answered:
			if n.lost++; n.lost >= nearLost {
				*n = near{}
			}
		case inside(r.From) != n.private || r.From == internetHosts[0]:
			*n = near{} // The way is another one now.
		default:
			n.lost = 0
			n.pings = append(n.pings, r.RTT)
			n.pings = n.pings[max(0, len(n.pings)-nearKept):]
		}
		return
	}
	if !answered && !n.again {
		n.again = true
		return
	}
	here := n.next
	n.next, n.again = here+1, false
	switch {
	case answered && r.From == internetHosts[0]:
		n.found(second, n.inside)
	case answered && inside(r.From):
		if here > nearFirst { // The first one could be a second router at home.
			n.inside = here
		}
		if here == nearLast {
			n.found(second, n.inside)
		}
	case answered && n.inside == 0 && here <= nearFirst+1:
		// Many providers have public ones. Right behind the home it's theirs.
		*n = near{at: here}
	case answered:
		n.found(second, n.inside)
	case here == nearLast:
		if n.found(second, n.inside); n.at == 0 {
			n.rest = second + nearSoon
		}
	}
}

// found ends a search with the router at that place, 0 if there's none.
func (n *near) found(second int64, at uint8) {
	if at == 0 {
		*n = near{rest: second + nearAgain}
		return
	}
	*n = near{at: at, private: true}
}

// shared are the addresses that only providers use, for homes that share one.
var shared = netip.MustParsePrefix("100.64.0.0/10")

// inside says if addr only exists inside a network. On the internet nobody can
// use one, so the last on the way still belongs to the provider.
func inside(addr netip.Addr) bool { return addr.IsPrivate() || shared.Contains(addr) }

// Ping is the usual time to the provider, 0 if it isn't known.
func (n *near) Ping() time.Duration {
	if len(n.pings) < nearEnough {
		return 0
	}
	return median(slices.Clone(n.pings))
}

// pingProvider sends the ping of this second, if there's one.
func (w *Watch) pingProvider(ctx context.Context, p pinger, second int64) {
	w.mu.Lock()
	if w.nearOn != w.network {
		w.near, w.nearOn = near{}, w.network
	}
	network := w.network
	var ttl uint8
	// In a tunnel the way starts at its other end, and that's not the provider.
	if ctx.Err() == nil && !w.paused && !w.tunnel && w.places[router].hosts.addr().IsValid() {
		ttl = w.near.ask(second)
	}
	w.mu.Unlock()
	if ttl == 0 {
		return
	}
	r, err := p.PingRouter(internetHosts[0], ttl, answerWithin)
	w.mu.Lock()
	defer w.mu.Unlock()
	if ctx.Err() != nil || network != w.network || w.paused || errors.Is(err, ping.ErrNoNetwork) {
		return
	}
	w.near.heard(second, r, err)
}
