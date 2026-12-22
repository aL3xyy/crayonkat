package connection

import "time"

const (
	// outageAfter is how many lost pings in a row make an outage. One host that
	// stops can't get there: after 3 the other one is asked, see hosts.
	outageAfter = 5
	// wakeUp is the same before the first answer after a start or sleep. WiFi
	// needs a few seconds then, and that's nobody's outage.
	wakeUp = 30
	// backAfter is how many answers in a row end it.
	backAfter = 3
	// unseenAfter is how many seconds can be missing in between. Longer, and
	// the computer slept.
	unseenAfter = 10
	// saveAgain is how often one that goes on is handed over again, so a power
	// cut in the middle doesn't lose it.
	saveAgain = 60
)

// Outage is a time without internet.
type Outage struct {
	Start time.Time // The first ping without an answer.
	End   time.Time // The first answer after it. Until then the newest ping without one.
	State OutageState
	Cause Cause // Provider, Home, HomeOrProvider or NoConnection.
}

type OutageState int

const (
	Going  OutageState = iota
	Over               // The internet came back.
	Unseen             // Nobody measured the end: sleep, Stop or a power cut. It took at least until End.
)

// outages finds the outages in the pings to the internet.
type outages struct {
	first, last int64 // The silent stretch: its first and its newest silent second. 0 if there's none.
	silent      int   // Lost pings in it. Seconds nobody measured don't count.
	open        bool  // It's long enough to be an outage.
	saved       int64 // When it was last handed over.
	back        int64 // The first answer after it.
	answers     int   // In a row since then.

	// maybe is set when the internet worked without a ping, right after a
	// silent stretch. Either it just came back, and pings get answers again, or
	// this network blocks them, and they don't.
	maybe bool
	after int // Lost pings since then.

	blocked bool // This network blocks pings.

	newest int64 // The newest second with a ping.
	awake  bool  // Something answered since the start or the last gap.
	blame  [Provider + 1]int
}

// next takes what one second said about the internet and the router.
// routerAnswers is false if the router never did, then its silence says
// nothing. It returns the outages to save. The same one comes several times,
// always with the same start.
func (o *outages) next(second int64, internet, router Ping, routerAnswers bool) []Outage {
	if internet == NotMeasured {
		return nil
	}
	var save []Outage
	if o.gap(second) {
		save = o.stop()
	}
	o.newest = second

	if _, ok := internet.RTT(); ok {
		o.awake, o.blocked = true, false
		if o.maybe {
			save = append(save, o.outage(Over, second))
		}
		if !o.open {
			o.reset()
			return save
		}
		if o.answers++; o.answers == 1 {
			o.back = second
		}
		if o.answers == backAfter {
			save = append(save, o.outage(Over, o.back))
			o.reset()
		}
		return save
	}

	if o.maybe {
		if o.after++; o.after >= outageAfter {
			o.blocked = true
			o.reset()
		}
		return save
	}

	o.answers = 0
	if o.first == 0 {
		o.first = second
	}
	o.last = second
	o.blame[suspect(internet, router, routerAnswers)]++
	o.silent++
	if o.enough(second) {
		o.open, o.saved = true, second
		save = append(save, o.outage(Going, second))
	}
	return save
}

// gap says if nothing was measured for a while before this second, or the clock
// was set back. Then what came before has nothing to do with it, and next ends
// it.
func (o *outages) gap(second int64) bool {
	since := second - o.newest
	return o.newest > 0 && (since <= 0 || since > unseenAfter)
}

// due says if another lost ping in this second would start an outage, or have
// one saved again.
func (o *outages) due(second int64) bool {
	if o.maybe || o.gap(second) {
		return false
	}
	with := *o
	with.silent++
	return with.enough(second)
}

// enough says if there are enough lost pings for an outage, or if it's time to
// save the one that's going on again.
func (o *outages) enough(second int64) bool {
	if o.open {
		return second-o.saved >= saveAgain
	}
	if !o.awake {
		return o.silent >= wakeUp
	}
	return o.silent >= outageAfter
}

// works is for when pings stay without an answer but the internet is there.
// Some offices, hotels and VPNs let no pings through. Only call it when due.
func (o *outages) works(second int64) []Outage {
	o.newest, o.awake = second, true
	if !o.open && !o.blocked {
		o.maybe = true
		return nil
	}
	var save []Outage
	if o.open {
		save = append(save, o.outage(Over, second))
	}
	o.blocked = true
	o.reset()
	return save
}

// suspect is who to blame for one silent second.
func suspect(internet, router Ping, routerAnswers bool) Cause {
	_, ok := router.RTT()
	switch {
	case internet == NoNetwork:
		return NoConnection
	case ok:
		return Provider
	case router == Lost && routerAnswers:
		return Home
	}
	return HomeOrProvider
}

// stop is for when nothing is measured anymore.
func (o *outages) stop() []Outage {
	var save []Outage
	switch {
	case o.open && o.answers > 0:
		save = append(save, o.outage(Over, o.back))
	case o.open:
		save = append(save, o.outage(Unseen, o.last))
	}
	*o = outages{}
	return save
}

// reset forgets the silent stretch.
func (o *outages) reset() { *o = outages{newest: o.newest, awake: o.awake, blocked: o.blocked} }

func (o *outages) outage(s OutageState, end int64) Outage {
	// The one with the most seconds. A router that restarts is silent first,
	// and then answers while its line comes up.
	cause := HomeOrProvider
	for c, n := range o.blame {
		if n > o.blame[cause] {
			cause = Cause(c)
		}
	}
	return Outage{Start: time.Unix(o.first, 0), End: time.Unix(end, 0), State: s, Cause: cause}
}
