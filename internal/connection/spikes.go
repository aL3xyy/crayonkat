package connection

import (
	"slices"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
)

// SpikeCauses is how many spikes looked like what. It's blame for a single
// spike: a guess, from what the router and the internet did in the same
// seconds.
type SpikeCauses struct {
	WiFi           int `json:"wifi,omitzero"`
	Home           int `json:"home,omitzero"` // The router, or the cable to it.
	HomeOrProvider int `json:"home_or_provider,omitzero"`
	Provider       int `json:"provider,omitzero"`
	GameServer     int `json:"game_server,omitzero"` // Or the way to it.
	TooShort       int `json:"too_short,omitzero"`   // Nobody else noticed it, and that can be chance.
}

// slowerNearby is how much slower than usual the router or the internet has to
// be to be part of a spike. Less than spikeOver, so a spike that's just over
// the limit at the server isn't just under it at the others.
const slowerNearby = spikeOver / 2

// nearby is the router or the internet, as something to compare a spike with.
type nearby struct {
	usual []time.Duration
	last  glance
	prev  glance
	spike struct{ slow, fine int } // Seconds, in the spike that's going on.
}

// glance is what one second says. Neither means it says nothing.
type glance struct{ slow, fine bool }

func (n *nearby) see(p Ping) {
	n.prev, n.last = n.last, glance{}
	known := len(n.usual) >= enough // Never for a router that ignores pings.
	rtt, ok := p.RTT()
	if known && p != NotMeasured {
		n.last.slow = !ok || rtt > median(slices.Clone(n.usual))+slowerNearby
		n.last.fine = !n.last.slow
	}
	if ok {
		n.usual = lastOf(append(n.usual, rtt))
	}
}

func (n *nearby) startSpike() {
	n.spike.slow, n.spike.fine = 0, 0
	if n.prev.slow {
		n.spike.slow++
	}
}

// count adds the last glance to the spike. Right before and after a spike, only
// a slow one says something: the pings of a second don't leave at the same
// moment, so the others can notice it a second earlier or later.
func (n *nearby) count(inside bool) {
	if n.last.slow {
		n.spike.slow++
	}
	if n.last.fine && inside {
		n.spike.fine++
	}
}

func lastOf(usual []time.Duration) []time.Duration {
	return usual[max(len(usual)-usualOf, 0):]
}

// endSpike decides what the spike looked like, if there's one.
func (r *running) endSpike() {
	if !r.inSpike {
		return
	}
	r.inSpike = false
	// Slow for at least half of the spike. In a long one, a single slow ping
	// is something else.
	slow := func(n *nearby) bool { return n.spike.slow > 0 && 2*n.spike.slow >= r.spikeLen }
	fine := func(n *nearby) bool { return !slow(n) && n.spike.fine >= 2 }
	c := &r.causes
	switch router, internet := &r.router, &r.internet; {
	case fine(internet):
		c.GameServer++
	case !slow(internet):
		c.TooShort++
	case len(router.usual) < enough:
		c.HomeOrProvider++
	case slow(router) && r.spikeLink == ping.WiFi:
		c.WiFi++
	case slow(router):
		c.Home++
	case fine(router):
		c.Provider++
	default:
		c.TooShort++
	}
}
