package connection

import "time"

// tooLong is a gap between two readings that isn't "right now" anymore, like
// after sleep.
const tooLong = 5 * time.Second

// From here on a slow internet is likely the download's or upload's own doing:
// the pings wait in line behind it. A game needs less than 1.
const (
	busyDown = 10 // Mbit/s on average.
	busyUp   = 3
)

// Speed is what this computer moves right now, all programs together. It's not
// how fast the line could be, and other devices at home aren't in it.
type Speed struct {
	Down, Up float64 // Mbit/s.
	Known    bool
}

// meter turns the byte counters of an adapter into a speed.
type meter struct {
	card    uint32
	in, out uint64
	at      time.Time // Zero without a reading.
}

// next takes a reading and compares it with the one before. The speed isn't
// known if they don't belong together: another adapter, or a counter that
// started over.
func (m *meter) next(card uint32, in, out uint64, ok bool, at time.Time) Speed {
	was := *m
	if !ok {
		*m = meter{}
		return Speed{}
	}
	*m = meter{card, in, out, at}
	took := at.Sub(was.at)
	if was.at.IsZero() || was.card != card || in < was.in || out < was.out || took <= 0 || took > tooLong {
		return Speed{}
	}
	mbit := func(bytes uint64) float64 { return float64(bytes) * 8 / 1e6 / took.Seconds() }
	return Speed{Down: mbit(in - was.in), Up: mbit(out - was.out), Known: true}
}

// readSpeed runs once a second.
func (w *Watch) readSpeed() {
	w.mu.Lock()
	card := w.card
	w.mu.Unlock()
	in, out, ok := w.moved(card) // Asks Windows, so not while others wait for mu.
	w.mu.Lock()
	defer w.mu.Unlock()
	paused := w.paused || w.wasPaused
	w.wasPaused = w.paused
	// Turned off or on another network in the meantime.
	w.speed = w.meter.next(card, in, out, ok && card == w.card, w.now())
	if !w.speed.Known {
		w.speeds, w.quiet, w.wasSlow = nil, 0, false
		return
	}
	s := w.speed
	// The checkup fills the line, and no ping is judged meanwhile. The first
	// reading after it is still about its last second.
	if paused {
		s = Speed{}
	}
	w.speeds = append(w.speeds, s)
	w.speeds = w.speeds[max(0, len(w.speeds)-window):]
	state := w.state(internet, w.now().Unix())
	if state == Good {
		w.wasSlow = false // Whatever comes now is new.
	}
	// Also from its first second on, when the average is still low.
	if w.muchTraffic() || s.Down >= busyDown || s.Up >= busyUp {
		w.quiet = 0
		return
	}
	// The pings that a download made slow have to be out of the numbers first.
	if w.quiet++; w.quiet > window && (state == Unstable || state == Bad) {
		w.wasSlow = true
	}
}

// muchTraffic tells if this computer moved a lot in the time the boxes are about.
func (w *Watch) muchTraffic() bool {
	var down, up float64
	for _, s := range w.speeds {
		down, up = down+s.Down, up+s.Up
	}
	return down >= busyDown*window || up >= busyUp*window
}

// busy tells if the traffic of this computer is likely what makes the internet
// slow. It isn't if the internet was slow before it, or if many pings get
// lost: a full line mostly makes them wait. mu must be held.
func (w *Watch) busy(now int64) bool {
	return w.muchTraffic() && !w.wasSlow && Sum(w.places[internet].track.upTo(now, window)).Lost < badLost
}
