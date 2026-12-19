package status

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// monitors makes 10s monitors with the given names, for tests that only care
// about names.
func monitors(names ...string) []scheduler.Monitor {
	ms := make([]scheduler.Monitor, len(names))
	for i, n := range names {
		ms[i] = scheduler.Monitor{Name: n, Target: "https://" + n + ".example", Interval: 10 * time.Second}
	}
	return ms
}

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
			s := NewStore(monitors("blog"))
			record(s, "blog", tt.records)
			got := latencies(s.Snapshot()[0].Checks)
			if !slices.Equal(got, tt.want) {
				t.Errorf("latencies = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStoreRecordKeepsResult(t *testing.T) {
	s := NewStore(monitors("blog"))
	at := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	expiry := at.Add(30 * 24 * time.Hour)
	res := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonHTTPStatus, StatusCode: 503, Latency: 2 * time.Second, CertExpiry: expiry}
	s.Record("blog", res, at)

	want := Check{Status: probe.StatusDown, Reason: probe.ReasonHTTPStatus, StatusCode: 503, Latency: 2 * time.Second, CertExpiry: expiry, At: at}
	if got := s.Snapshot()[0].Checks; len(got) != 1 || got[0] != want {
		t.Errorf("checks = %+v, want [%+v]", got, want)
	}
}

func TestStoreOrderAndUnknownNames(t *testing.T) {
	// Not alphabetical: the page should list monitors in file order.
	s := NewStore(monitors("shop", "api", "blog"))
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
	s := NewStore(monitors("blog"))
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
	s := NewStore(monitors("blog"))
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

	if got := len(s.Snapshot()[0].Checks); got != HistorySize {
		t.Errorf("checks = %d, want %d", got, HistorySize)
	}
}

func TestStoreKeepsMonitorConfig(t *testing.T) {
	// The details need the target (for the optional link and the kind of
	// check) and the interval (for "every 30s"), not just the name.
	m := scheduler.Monitor{Name: "shop", Target: "tcp://db.internal:5432", Interval: 30 * time.Second}
	s := NewStore([]scheduler.Monitor{m})

	got := s.Snapshot()[0]
	if got.Name != m.Name || got.Target != m.Target || got.Interval != m.Interval {
		t.Errorf("snapshot = %q %q %s, want %q %q %s", got.Name, got.Target, got.Interval, m.Name, m.Target, m.Interval)
	}
}

func TestStoreSetMonitors(t *testing.T) {
	blog := scheduler.Monitor{Name: "blog", Target: "https://blog.example", Interval: 30 * time.Second}
	shop := scheduler.Monitor{Name: "shop", Target: "https://shop.example", Interval: 30 * time.Second}
	s := NewStore([]scheduler.Monitor{blog, shop})
	record(s, "blog", 3)
	record(s, "shop", 3)

	// Changed interval on shop, new target on blog, one added in front.
	slower := shop
	slower.Interval = time.Minute
	moved := blog
	moved.Target = "https://new.example"
	added := scheduler.Monitor{Name: "api", Target: "dns://api.example", Interval: time.Minute}
	s.SetMonitors([]scheduler.Monitor{added, slower, moved}, scheduler.Rename{})

	snap := s.Snapshot()
	var got []string
	for _, m := range snap {
		got = append(got, fmt.Sprintf("%s:%d", m.Name, len(m.Checks)))
	}
	// In the new order. A new interval keeps the history (it's the same
	// site); a new target starts over, or old results would show under it.
	if want := []string{"api:0", "shop:3", "blog:0"}; !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
	if snap[1].Interval != time.Minute {
		t.Errorf("shop interval = %s, want 1m", snap[1].Interval)
	}

	// Removed monitors are gone, and recording for them is ignored.
	s.SetMonitors([]scheduler.Monitor{slower}, scheduler.Rename{})
	record(s, "blog", 1)
	if snap := s.Snapshot(); len(snap) != 1 || snap[0].Name != "shop" {
		t.Errorf("after removing = %+v, want only shop", snap)
	}
}

func TestStoreRename(t *testing.T) {
	s := NewStore(monitors("blog", "shop"))
	record(s, "blog", 3)
	record(s, "shop", 5)
	list := monitors("news", "shop", "blog")
	list[0].Target = "https://blog.example"
	list[2].Target = "https://other.example" // The old name, used for a new site.
	s.SetMonitors(list, scheduler.Rename{From: "blog", To: "news"})
	for i, want := range []int{3, 5, 0} {
		if m := s.Snapshot()[i]; len(m.Checks) != want {
			t.Errorf("%s has %d checks, want %d", m.Name, len(m.Checks), want)
		}
	}
}
