package connection

import "net/netip"

// tryOther is how many lost pings in a row it takes to ask another address.
const tryOther = 3

// hosts are the addresses of one place, like Cloudflare and Google for the
// internet. It picks which one to ask, and finds out whether lost pings are the
// fault of that host or of the connection:
//
//  1. The host loses 3 in a row: ask the next one.
//  2. That one answers: ask the first once more.
//  3. Still nothing, so it's the host. Its lost pings don't count, and the
//     other one takes over. If it does answer, the connection was gone for a
//     moment, and the lost pings stay.
//
// It doesn't go back by itself. Two hosts can be a few milliseconds apart, so
// every change shows up as jitter.
type hosts struct {
	addrs []netip.Addr
	main  int
	step  hostStep
	lost  []int64 // Seconds main lost in a row.
}

type hostStep int

const (
	askMain hostStep = iota
	askOther
	askMainAgain
)

// addr is the one to ask now. It isn't valid if there's none.
func (h *hosts) addr() netip.Addr {
	switch {
	case len(h.addrs) == 0:
		return netip.Addr{}
	case h.step == askOther:
		return h.addrs[h.next()]
	}
	return h.addrs[h.main]
}

func (h *hosts) next() int { return (h.main + 1) % len(h.addrs) }

// heard takes what came back from addr. It returns the seconds that were the
// host's fault.
func (h *hosts) heard(second int64, p Ping) (hostsFault []int64) {
	if len(h.addrs) < 2 {
		return nil // Nobody else to ask.
	}
	_, answered := p.RTT()
	switch {
	case h.step == askMain && p == Lost:
		if h.lost = append(h.lost, second); len(h.lost) >= tryOther {
			h.step = askOther
		}
		return nil
	case h.step == askOther && answered:
		h.step = askMainAgain
		return nil
	case h.step == askOther && p == Lost:
		// Neither answers. Go on with the other one, so it's found out when
		// either of them is back.
		*h = hosts{addrs: h.addrs, main: h.next()}
		return nil
	case h.step == askMainAgain && p == Lost:
		hostsFault = append(h.lost, second)
		*h = hosts{addrs: h.addrs, main: h.next()}
		return hostsFault
	}
	*h = hosts{addrs: h.addrs, main: h.main}
	return nil
}
