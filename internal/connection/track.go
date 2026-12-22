package connection

const (
	// kept is how many seconds stay in memory, 10 minutes.
	kept = 600
	// setBack is how far the clock may jump back before the history starts
	// over. Windows corrects it by a second or two now and then.
	setBack = 10
)

// track is the last 10 minutes of one place, a ring with a slot for each
// second. The second decides the slot, so one that was missed stays a gap and
// can't push the others out of place.
type track struct {
	pings [kept]Ping
	last  int64 // The newest second in it, 0 if it's empty.
}

func (t *track) put(second int64, p Ping) {
	switch ahead := second - t.last; {
	case t.last == 0, ahead >= kept, ahead < -setBack:
		*t = track{}
	case ahead <= 0:
		return // That second is taken. Wait until the clock has caught up.
	default:
		// The slots in between still hold what was there 10 minutes ago.
		for s := t.last + 1; s < second; s++ {
			t.pings[s%kept] = NotMeasured
		}
	}
	t.pings[second%kept] = p
	t.last = second
}

// erase makes a second a gap.
func (t *track) erase(second int64) {
	if second <= t.last && second > t.last-kept {
		t.pings[second%kept] = NotMeasured
	}
}

// upTo returns n seconds, oldest first. The last one is to.
func (t *track) upTo(to int64, n int) []Ping {
	pings := make([]Ping, n)
	for i := range pings {
		s := to - int64(n-1-i)
		if s <= t.last && s > t.last-kept {
			pings[i] = t.pings[s%kept]
		}
	}
	return pings
}
