package outage

import (
	"slices"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

const (
	up       = probe.StatusUp
	degraded = probe.StatusDegraded
	down     = probe.StatusDown
	unknown  = probe.StatusUnknown
)

var base = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

func at(i int) time.Time { return base.Add(time.Duration(i) * time.Minute) }

func TestNext(t *testing.T) {
	tests := []struct {
		name   string
		start  State
		checks []probe.Status // One a minute, from minute 0.
		want   []Event
		// The state at the end.
		down  bool
		since time.Time
	}{
		{"fine", State{}, []probe.Status{up, degraded, up}, []Event{None, None, None}, false, time.Time{}},
		{"one failure is a blip", State{}, []probe.Status{up, down, up}, []Event{None, None, None}, false, time.Time{}},
		{"one failure so far", State{}, []probe.Status{up, down}, []Event{None, None}, false, at(1)},
		// It started with the first failure, not with the one that proved it.
		{"two in a row", State{}, []probe.Status{up, down, down}, []Event{None, None, Started}, true, at(1)},
		{"reported once", State{}, []probe.Status{down, down, down, down}, []Event{None, Started, None, None}, true, at(0)},
		{"ends on up", State{}, []probe.Status{down, down, up, up}, []Event{None, Started, Ended, None}, false, time.Time{}},
		{"ends on degraded", State{}, []probe.Status{down, down, degraded}, []Event{None, Started, Ended}, false, time.Time{}},
		{"an answer resets the count", State{}, []probe.Status{down, up, down}, []Event{None, None, None}, false, at(2)},
		{"degraded resets it too", State{}, []probe.Status{down, degraded, down}, []Event{None, None, None}, false, at(2)},
		{"unknown doesn't", State{}, []probe.Status{down, unknown, down}, []Event{None, None, Started}, true, at(0)},
		{"unknown doesn't end it", State{}, []probe.Status{down, down, unknown}, []Event{None, Started, None}, true, at(0)},
		{"a second outage", State{}, []probe.Status{down, down, up, down, down}, []Event{None, Started, Ended, None, Started}, true, at(3)},
		{"already down before the restart", Open(at(-9), probe.ReasonDNS), []probe.Status{down, down}, []Event{None, None}, true, at(-9)},
		{"back up after the restart", Open(at(-9), probe.ReasonDNS), []probe.Status{unknown, up}, []Event{None, Ended}, false, time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.start
			var got []Event
			for i, status := range tt.checks {
				var ev Event
				s, ev = s.Next(status, probe.ReasonTimeout, at(i))
				got = append(got, ev)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("events = %v, want %v", got, tt.want)
			}
			if s.Down != tt.down || !s.Since.Equal(tt.since) {
				t.Errorf("ended down=%v since %s, want %v since %s", s.Down, s.Since, tt.down, tt.since)
			}
		})
	}
}

// The first failure says why it went down. Later ones are often only
// timeouts.
func TestReasonIsTheFirst(t *testing.T) {
	s, _ := State{}.Next(down, probe.ReasonRefused, at(0))
	s, _ = s.Next(down, probe.ReasonTimeout, at(1))
	if s.Reason != probe.ReasonRefused {
		t.Errorf("reason = %s, want %s", s.Reason, probe.ReasonRefused)
	}
}

// A failure from before the internet was gone says little about now, so it
// doesn't count towards a new outage. One that was already reported goes on.
func TestNoInternetResetsTheCount(t *testing.T) {
	s, _ := State{}.Next(down, probe.ReasonTimeout, at(0))
	s, _ = s.Next(unknown, probe.ReasonNoInternet, at(1))
	s, ev := s.Next(down, probe.ReasonTimeout, at(2))
	if ev != None || !s.Since.Equal(at(2)) {
		t.Errorf("one failure since the internet is back: event %v, since %s", ev, s.Since)
	}
	if s, ev = s.Next(down, probe.ReasonTimeout, at(3)); ev != Started || !s.Since.Equal(at(2)) {
		t.Errorf("two failures: event %v, since %s", ev, s.Since)
	}
	if s, ev = s.Next(unknown, probe.ReasonNoInternet, at(4)); ev != None || !s.Down {
		t.Errorf("no internet during an outage: event %v, down %v", ev, s.Down)
	}
}

// The count starts over once, not every time. An internet that keeps dropping
// would otherwise hide a site that's really down for good.
func TestUnstableInternetDoesntHideAnOutage(t *testing.T) {
	var s State
	var ev Event
	for i := range 5 {
		if i%2 == 0 {
			s, ev = s.Next(down, probe.ReasonTimeout, at(i))
		} else {
			s, ev = s.Next(unknown, probe.ReasonNoInternet, at(i))
		}
		if want := i == 4; (ev == Started) != want {
			t.Errorf("check %d: event %v", i, ev)
		}
	}
	if !s.Since.Equal(at(2)) {
		t.Errorf("since %s, want the first failure that counts", s.Since)
	}
	// Once it answered, the next failure can be the internet going away again.
	s, _ = s.Next(up, "", at(5))
	s, _ = s.Next(down, probe.ReasonTimeout, at(6))
	s, _ = s.Next(unknown, probe.ReasonNoInternet, at(7))
	if s, ev = s.Next(down, probe.ReasonTimeout, at(8)); ev != None {
		t.Errorf("after an answer: event %v, since %s", ev, s.Since)
	}
	// No internet before the first failure says nothing about that failure.
	s, _ = State{}.Next(unknown, probe.ReasonNoInternet, at(0))
	s, _ = s.Next(down, probe.ReasonTimeout, at(1))
	s, _ = s.Next(unknown, probe.ReasonNoInternet, at(2))
	if _, ev = s.Next(down, probe.ReasonTimeout, at(3)); ev != None {
		t.Errorf("no internet first: event %v", ev)
	}
}
