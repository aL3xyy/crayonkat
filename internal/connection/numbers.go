// Package connection measures this machine's own connection: a ping every
// second to the router, the internet and one game server. Comparing the three
// tells where a problem is.
package connection

import "time"

// Ping is what one second said about one place: how long the answer took, in
// tenths of a millisecond, or one of the three below. Two bytes, so the
// seconds are small enough to keep.
type Ping uint16

const (
	// NotMeasured is a second without a ping, because the computer slept or
	// this was off. It says nothing about the connection. It's 0, so a second
	// nobody wrote down is one of these.
	NotMeasured Ping = 0
	// NoNetwork is a ping that couldn't leave this machine.
	NoNetwork Ping = 65534
	// Lost is a ping without an answer.
	Lost Ping = 65535
)

const tenth = time.Millisecond / 10

func took(rtt time.Duration) Ping {
	return Ping(min(max(rtt.Round(tenth)/tenth, 1), time.Duration(NoNetwork-1)))
}

// RTT is how long the answer took, and false if there was none.
func (p Ping) RTT() (time.Duration, bool) {
	if p == NotMeasured || p >= NoNetwork {
		return 0, false
	}
	return time.Duration(p) * tenth, true
}

// Numbers sums up some seconds of one place. The times are 0 if nothing
// came back.
type Numbers struct {
	Measured int // Seconds with a ping, lost ones too.
	Lost     int // Also counts the ones that couldn't leave.
	Average  time.Duration
	Lowest   time.Duration
	Highest  time.Duration
	Jitter   time.Duration // How much the ping changes from one to the next, on average.
}

// Sum sums up pings that came one after the other.
func Sum(pings []Ping) Numbers {
	var n Numbers
	var total, changes, before time.Duration // before is 0 when there's nothing to compare with.
	answers, pairs := 0, 0
	for _, p := range pings {
		if p == NotMeasured {
			// It can stand for an hour of sleep. The pings on both sides have
			// nothing to do with each other.
			before = 0
			continue
		}
		n.Measured++
		rtt, ok := p.RTT()
		if !ok {
			n.Lost++
			continue
		}
		if answers == 0 {
			n.Lowest = rtt
		}
		answers++
		total += rtt
		n.Lowest, n.Highest = min(n.Lowest, rtt), max(n.Highest, rtt)
		if before > 0 {
			pairs++
			changes += (rtt - before).Abs()
		}
		before = rtt
	}
	if answers > 0 {
		n.Average = total / time.Duration(answers)
	}
	if pairs > 0 {
		n.Jitter = changes / time.Duration(pairs)
	}
	return n
}

// State is how one place is doing.
type State int

const (
	None      State = iota // There's no such place: no router, or no game picked.
	Measuring              // Too few pings to say anything.
	Silent                 // Never answered. Some routers and servers ignore pings.
	Offline                // This machine has no network.
	Good
	Unstable
	Bad
)

func (s State) String() string {
	return [...]string{"none", "measuring", "silent", "offline", "good", "unstable", "bad"}[s]
}

// The limits, for the last 30 seconds. Counts and not percent, because one
// lost ping out of 30 is already 3%.
const (
	window       = 30
	enough       = 5 // Pings it takes to say anything.
	unstableLost = 2
	badLost      = 4
	// The page colors a jitter the same way.
	UnstableJitter = 12 * time.Millisecond
	BadJitter      = 60 * time.Millisecond
)

// judge looks at the last pings of a place. answered says if it ever did.
func judge(pings []Ping, answered bool) State {
	n := Sum(pings)
	latest := NotMeasured
	for _, p := range pings {
		if p != NotMeasured {
			latest = p
		}
	}
	switch {
	case n.Measured < enough:
		return Measuring
	case latest == NoNetwork:
		return Offline
	case !answered:
		return Silent
	case n.Lost >= badLost || n.Jitter >= BadJitter:
		return Bad
	case n.Lost >= unstableLost || n.Jitter >= UnstableJitter:
		return Unstable
	}
	return Good
}
