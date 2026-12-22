package connection

import "slices"

// PerMinute is how many pings a minute has.
const PerMinute = 60

// late is how many seconds after a minute it's handed over. The last ping can
// still be on its way, and one that makes sure of an outage takes longer.
const late = 5

// The names of the first two places. A game server has its ID.
const (
	RouterID   = "router"
	InternetID = "internet"
)

// Minute is a minute of every place that was measured in it.
type Minute struct {
	Start int64 // Unix seconds, a full minute.
	// PerMinute pings for each place, by its ID. Told again about the same
	// minute, they add to what was there: after Stop and Start each time has
	// its own seconds.
	Pings map[string][]Ping
}

// OnMinute sets what hears about every minute once it's over. It mustn't
// block or call the watch.
func (w *Watch) OnMinute(fn func(Minute)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.minute = fn
}

// note hands over the minutes that are done. It has to run before a ping is
// written down: after sleep or a new time on the clock, that one pushes out
// what was there. mu must be held.
func (w *Watch) note(now int64) {
	running := now - now%PerMinute
	oldest := running - kept + PerMinute
	if w.noted < oldest || now < w.seen {
		w.rest(w.seen, everyone)
		w.noted = max(oldest, min(w.noted, running))
	}
	w.seen = now
	for ; w.noted+PerMinute+late <= now; w.noted += PerMinute {
		w.hand(w.noted, everyone)
	}
}

// everyone stands for all places in rest and hand.
const everyone = -1

// noteAll hands over the minute that's running too, for when a place, or
// everyone, is about to be forgotten. mu must be held.
func (w *Watch) noteAll(only int) {
	now := w.now().Unix()
	w.note(now)
	w.rest(now, only)
}

// rest hands over what note hasn't yet, up to a second. mu must be held.
func (w *Watch) rest(to int64, only int) {
	for m := w.noted; m <= to; m += PerMinute {
		w.hand(m, only)
	}
}

func (w *Watch) hand(start int64, only int) {
	m := Minute{Start: start, Pings: map[string][]Ping{}}
	for i := range w.places {
		if only != everyone && i != only {
			continue
		}
		pings := w.places[i].track.upTo(start+PerMinute-1, PerMinute)
		if slices.ContainsFunc(pings, func(p Ping) bool { return p != NotMeasured }) {
			m.Pings[w.places[i].id(i)] = pings
		}
	}
	if len(m.Pings) > 0 {
		w.minute(m)
	}
}

func (p *place) id(i int) string {
	switch i {
	case router:
		return RouterID
	case internet:
		return InternetID
	}
	return p.server.ID
}

// Recent returns the last 10 minutes of a place, second by second, and the
// second of the newest one. Nil if it isn't watched.
func (w *Watch) Recent(id string) (pings []Ping, last int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.places {
		if w.places[i].id(i) == id {
			last = w.newest(i, w.now().Unix())
			return w.places[i].track.upTo(last, kept), last
		}
	}
	return nil, 0
}

// newest is the second of the last ping that's back. The one of this second is
// often still out, and a picture up to now would stop short of the edge. mu
// must be held.
func (w *Watch) newest(i int, now int64) int64 {
	last := w.places[i].track.last
	if behind := now - last; behind > 0 && behind <= 2 {
		return last
	}
	return now
}
