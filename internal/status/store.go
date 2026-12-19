// Package status keeps recent check results in memory and serves them as the
// status page.
package status

import (
	"slices"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// HistorySize is how many checks the page keeps per monitor. That's 10 minutes
// on a 10s monitor and an hour on a 1m one, enough for the uptime bar.
const HistorySize = 60

// Check is one finished check, as the page needs it.
type Check struct {
	Status     probe.Status
	Reason     probe.Reason
	StatusCode int // HTTP checks only, 0 otherwise
	Latency    time.Duration
	CertExpiry time.Time // zero unless the check spoke TLS
	At         time.Time // when the check finished
}

// MonitorStatus is one monitor's config and its recent checks, oldest first.
type MonitorStatus struct {
	Name     string
	Target   string
	Interval time.Duration
	Checks   []Check
}

// staleSlack is how much later than planned a check may finish and still be
// on time: the 15s a check can take at most.
const staleSlack = 15 * time.Second

// current returns the latest check, if it's recent enough to say how the site
// is doing now. It isn't when two runs in a row are missing, like after
// CrayonKat was off or the laptop slept. A check from the future doesn't
// count either: a Pi without a battery clock starts with an old time.
func (m MonitorStatus) current(now time.Time) (Check, bool) {
	if len(m.Checks) == 0 {
		return Check{}, false
	}
	last := m.Checks[len(m.Checks)-1]
	return last, now.Sub(last.At).Abs() <= 2*m.Interval+staleSlack
}

// history is a ring buffer: a fixed array where the newest check overwrites
// the oldest one, so memory stays the same however long the program runs.
type history struct {
	checks [HistorySize]Check
	next   int // the slot the next check goes into
	count  int // how many slots are filled, up to HistorySize
}

// Store holds the recent checks of every monitor. The scheduler records into
// it while page requests read from it, so every access goes through mu.
type Store struct {
	mu       sync.Mutex
	config   []scheduler.Monitor // file order, which is the order on the page
	monitors map[string]*history
}

// NewStore makes a store for the given monitors. Every monitor gets an entry
// up front, so the page lists it before its first check comes in.
func NewStore(monitors []scheduler.Monitor) *Store {
	// Cloned so the caller changing its slice later can't change the page
	// behind the lock's back.
	s := &Store{config: slices.Clone(monitors), monitors: make(map[string]*history, len(monitors))}
	for _, m := range monitors {
		s.monitors[m.Name] = &history{}
	}
	return s
}

// SetMonitors replaces the monitors, in the new order. A monitor that keeps
// its target keeps its history, also under a new name: a new interval or name
// doesn't change the site. A new target starts over, or the old site's results
// would show under it. Removed monitors are dropped.
func (s *Store) SetMonitors(monitors []scheduler.Monitor, renamed scheduler.Rename) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := make(map[string]string, len(s.config))
	for _, m := range s.config {
		old[m.Name] = m.Target
	}
	histories := make(map[string]*history, len(monitors))
	for _, m := range monitors {
		name := m.Name
		if name == renamed.To {
			name = renamed.From
		}
		h, ok := s.monitors[name]
		if !ok || old[name] != m.Target {
			h = &history{}
		}
		histories[m.Name] = h
	}
	s.config, s.monitors = slices.Clone(monitors), histories
}

// Record saves one finished check. A name the store doesn't know is dropped:
// names come from the monitors file, so an unknown one would only add a ghost
// row to the page.
func (s *Store) Record(name string, res probe.Result, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.monitors[name]
	if !ok {
		return
	}
	h.checks[h.next] = Check{
		Status:     res.Status,
		Reason:     res.Reason,
		StatusCode: res.StatusCode,
		Latency:    res.Latency,
		CertExpiry: res.CertExpiry,
		At:         at,
	}
	h.next = (h.next + 1) % HistorySize
	h.count = min(h.count+1, HistorySize)
}

// Snapshot returns a copy of every monitor's checks, oldest first. It's a
// copy so the page can read it while the scheduler keeps recording.
func (s *Store) Snapshot() []MonitorStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]MonitorStatus, 0, len(s.config))
	for _, m := range s.config {
		h := s.monitors[m.Name]
		checks := make([]Check, 0, h.count)
		// Once the ring has wrapped, the oldest check sits right after the
		// newest one, not at index 0. Start there and go around.
		oldest := (h.next - h.count + HistorySize) % HistorySize
		for i := range h.count {
			checks = append(checks, h.checks[(oldest+i)%HistorySize])
		}
		out = append(out, MonitorStatus{Name: m.Name, Target: m.Target, Interval: m.Interval, Checks: checks})
	}
	return out
}
