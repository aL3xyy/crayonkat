package connection

import "net/netip"

// tryOther is how many lost pings in a row it takes to ask the other host.
const tryOther = 3

// hosts picks which of the two internet hosts to ask, and finds out whether
// lost pings are the fault of the host or of the connection:
//
//  1. The host loses 3 in a row: ask the other one.
//  2. The other one answers: ask the first once more.
//  3. Still nothing, so it's the host. Its lost pings don't count, and the
//     other one takes over. If it does answer, the connection was gone for a
//     moment, and the lost pings stay.
//
// It doesn't go back by itself. The two are a few milliseconds apart, so
// every change shows up as jitter.
type hosts struct {
	main int
	step hostStep
	lost []int64 // Seconds main lost in a row.
}

type hostStep int

const (
	askMain hostStep = iota
	askOther
	askMainAgain
)

func (h *hosts) addr() netip.Addr {
	if h.step == askOther {
		return internetHosts[1-h.main]
	}
	return internetHosts[h.main]
}

// heard takes what came back from addr. It returns the seconds that were the
// host's fault.
func (h *hosts) heard(second int64, p Ping) (hostsFault []int64) {
	_, answered := p.rtt()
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
		*h = hosts{main: 1 - h.main}
		return nil
	case h.step == askMainAgain && p == Lost:
		hostsFault = append(h.lost, second)
		*h = hosts{main: 1 - h.main}
		return hostsFault
	}
	*h = hosts{main: h.main}
	return nil
}
