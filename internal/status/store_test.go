package status

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// record adds n checks to name, the i-th with a latency of i ms, so tests
// can tell exactly which checks were kept and in what order.
func record(s *Store, name string, n int) {
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	for i := 1; i <= n; i++ {
		res := probe.Result{Status: probe.StatusUp, Latency: time.Duration(i) * time.Millisecond}
		s.Record(name, res, base.Add(time.Duration(i)*time.Second))
	}
}

// latencies returns the latency of each check in ms, oldest first.
func latencies(checks []Check) []int {
	var ms []int
	for _, c := range checks {
		ms = append(ms, int(c.Latency/time.Millisecond))
	}
	return ms
}

// seq returns from, from+1, ..., to.
func seq(from, to int) []int {
	var s []int
	for i := from; i <= to; i++ {
		s = append(s, i)
	}
	return s
}

func TestStoreHistory(t *testing.T) {
	tests := []struct {
		name    string
		records int
		want    []int
	}{
		{"no checks yet", 0, nil},
		{"a few", 3, seq(1, 3)},
		{"exactly full", 60, seq(1, 60)},
		// The usual ring buffer bug: after wrapping, the oldest kept check
		// must come first, not wherever the array happens to start.
		{"wrapped", 65, seq(6, 65)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewStore([]string{"blog"})
			record(s, "blog", tt.records)
			got := latencies(s.Snapshot()[0].Checks)
			if !slices.Equal(got, tt.want) {
				t.Errorf("latencies = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStoreRecordKeepsResult(t *testing.T) {
	s := NewStore([]string{"blog"})
	at := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	res := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout, Latency: 15 * time.Second}
	s.Record("blog", res, at)

	want := Check{Status: probe.StatusDown, Reason: probe.ReasonTimeout, Latency: 15 * time.Second, At: at}
	if got := s.Snapshot()[0].Checks; len(got) != 1 || got[0] != want {
		t.Errorf("checks = %+v, want [%+v]", got, want)
	}
}

func TestStoreOrderAndUnknownNames(t *testing.T) {
	// Not alphabetical: the page should list monitors in file order.
	s := NewStore([]string{"shop", "api", "blog"})
	record(s, "api", 1)
	// Every name comes from the monitors file, so an unknown one is a bug
	// somewhere else. Dropping it keeps the page from growing a ghost row.
	record(s, "nope", 1)

	snap := s.Snapshot()
	var names []string
	for _, m := range snap {
		names = append(names, m.Name)
	}
	if want := []string{"shop", "api", "blog"}; !slices.Equal(names, want) {
		t.Errorf("names = %v, want %v", names, want)
	}
	if len(snap[0].Checks) != 0 || len(snap[1].Checks) != 1 {
		t.Errorf("checks per monitor = %d, %d, want 0, 1", len(snap[0].Checks), len(snap[1].Checks))
	}
}

func TestStoreSnapshotIsCopy(t *testing.T) {
	s := NewStore([]string{"blog"})
	record(s, "blog", 1)

	// The page reads a snapshot while the scheduler keeps recording. If
	// the snapshot shared memory with the store, changing one would change
	// the other.
	s.Snapshot()[0].Checks[0].Latency = time.Hour
	if got := s.Snapshot()[0].Checks[0].Latency; got != time.Millisecond {
		t.Errorf("latency after changing a snapshot = %s, want 1ms", got)
	}
}

func TestStoreConcurrent(t *testing.T) {
	// The scheduler records while page requests read. Run both at once so
	// -race catches any access without the lock.
	s := NewStore([]string{"blog"})
	var wg sync.WaitGroup
	wg.Go(func() { record(s, "blog", 500) })
	for range 4 {
		wg.Go(func() {
			for range 100 {
				s.Snapshot()
			}
		})
	}
	wg.Wait()

	if got := len(s.Snapshot()[0].Checks); got != historySize {
		t.Errorf("checks = %d, want %d", got, historySize)
	}
}
