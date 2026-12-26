// Package outage decides when a site counts as down. The outage list and the
// alerts both use it, so they can't disagree.
package outage

import (
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// failsToStart is how many checks in a row have to fail. A single failure is
// often a blip, and reporting every blip would make real outages easy to miss.
const failsToStart = 2

// Event says what a check changed.
type Event int

// The events.
const (
	None Event = iota
	Started
	Ended
)

// State is what's known about one site. The zero value is a site that's fine.
type State struct {
	Down   bool
	Since  time.Time    // The first failed check, zero without one.
	Reason probe.Reason // Why that check failed.
	fails  int
	// startedOver is true once a check without internet made the count start
	// over. It stays until the site answers.
	startedOver bool
}

// Open is the state of a site whose outage is already known, for picking it
// up after a restart.
func Open(since time.Time, reason probe.Reason) State {
	return State{Down: true, Since: since, Reason: reason, fails: failsToStart}
}

// Next returns the state after one more check, and what that check changed.
//
// UP and DEGRADED both mean the site answered. UNKNOWN says nothing about the
// site, so it changes nothing, not even the count. Only without internet the
// count starts over: a failure from before that was often the first sign of it.
// That happens once until the site answers again. With an internet that keeps
// dropping, a site that's really down would otherwise never count as down.
func (s State) Next(status probe.Status, reason probe.Reason, at time.Time) (State, Event) {
	switch status {
	case probe.StatusDown:
		if s.fails == 0 {
			s.Since, s.Reason = at, reason
		}
		s.fails++
		if !s.Down && s.fails >= failsToStart {
			s.Down = true
			return s, Started
		}
		return s, None
	case probe.StatusUp, probe.StatusDegraded:
		if s.Down {
			return State{}, Ended
		}
		return State{}, None
	default:
		if reason == probe.ReasonNoInternet && !s.Down && s.fails > 0 && !s.startedOver {
			return State{startedOver: true}, None
		}
		return s, None
	}
}
