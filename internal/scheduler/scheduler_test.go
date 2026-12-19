package scheduler

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

func TestRun(t *testing.T) {
	// Each row runs two monitors (every 10s and every 30s) for 60s of fake time
	// and counts how often each one was checked. 60s is a whole number of both
	// intervals, so the counts come out the same wherever jitter puts the first run.
	tests := []struct {
		name      string
		checkTime time.Duration
		want      map[string]int
	}{
		// 6 runs of the 10s monitor and 2 of the 30s one.
		{"on schedule", time.Second, map[string]int{"10s": 6, "30s": 2}},
		// A 25s check on a 10s monitor must not overlap itself, so it runs
		// only twice: at the start, and at the first slot after it finishes.
		{"check slower than interval", 25 * time.Second, map[string]int{"10s": 2, "30s": 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				monitors := []Monitor{
					{Name: "10s", Target: "10s", Interval: 10 * time.Second},
					{Name: "30s", Target: "30s", Interval: 30 * time.Second},
				}
				var mu sync.Mutex
				runs := map[string]int{}
				check := func(ctx context.Context, target string) probe.Result {
					mu.Lock()
					runs[target]++
					mu.Unlock()
					time.Sleep(tt.checkTime)
					return probe.Result{}
				}

				// Every check that ran must reach onResult, including ones that
				// finish after the deadline and get drained during the grace period.
				delivered := map[string]int{}
				onResult := func(m Monitor, res probe.Result, finishedAt time.Time) {
					delivered[m.Target]++
				}

				ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
				defer cancel()
				Run(ctx, monitors, 2, check, onResult, nil)

				if !maps.Equal(runs, tt.want) {
					t.Errorf("runs = %v, want %v", runs, tt.want)
				}
				if !maps.Equal(delivered, tt.want) {
					t.Errorf("results delivered = %v, want %v", delivered, tt.want)
				}
			})
		})
	}
}

func TestRunSpreadsFirstRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		monitors := make([]Monitor, 100)
		for i := range monitors {
			monitors[i] = Monitor{Name: fmt.Sprint(i), Target: fmt.Sprint(i), Interval: 10 * time.Second}
		}
		// Record when each check starts. Without jitter, all 100 start at 0s.
		start := time.Now()
		var mu sync.Mutex
		starts := map[time.Duration]bool{}
		check := func(ctx context.Context, target string) probe.Result {
			mu.Lock()
			starts[time.Since(start)] = true
			mu.Unlock()
			return probe.Result{}
		}

		// One interval long, so only the first runs are recorded.
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		Run(ctx, monitors, 100, check, ignoreResult, nil)

		if len(starts) < 90 {
			t.Errorf("100 monitors started at only %d different times, want them spread out", len(starts))
		}
	})
}

func TestRunGracePeriod(t *testing.T) {
	// The stop arrives while a check is running. Run should give that check
	// up to 5s to finish, then cancel it.
	tests := []struct {
		name      string
		checkTime time.Duration
		want      time.Duration
	}{
		{"check finishes within grace", 3 * time.Second, 3 * time.Second},
		{"check cut off after grace", time.Minute, 5 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, stop := context.WithCancel(t.Context())
				defer stop()

				// The check itself sends the stop, so it's sure to be mid-check.
				var stoppedAt time.Time
				check := func(ctx context.Context, target string) probe.Result {
					stoppedAt = time.Now()
					stop()
					select {
					case <-time.After(tt.checkTime):
					case <-ctx.Done():
					}
					return probe.Result{}
				}

				// The result comes in after the stop, during the drain. It must
				// still reach onResult, or the page and alerts would miss it.
				delivered := 0
				onResult := func(m Monitor, res probe.Result, finishedAt time.Time) { delivered++ }

				Run(ctx, []Monitor{{Name: "a", Target: "a", Interval: time.Minute}}, 1, check, onResult, nil)
				if got := time.Since(stoppedAt); got != tt.want {
					t.Errorf("Run returned %s after the stop, want %s", got, tt.want)
				}
				if delivered != 1 {
					t.Errorf("results delivered = %d, want 1", delivered)
				}
			})
		})
	}
}

// ignoreResult is an onResult for tests that don't look at results.
func ignoreResult(Monitor, probe.Result, time.Time) {}

func TestRunFinishedAt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Two checks are running when the stop arrives: one ends 1s later, the
		// other 4s later. Both results are read in the drain, after the slow
		// one is done. finishedAt must still say 1s for the fast one, not the
		// 4s at which it happened to be read.
		ctx, stop := context.WithCancel(t.Context())
		defer stop()

		var mu sync.Mutex
		started := 0
		var stoppedAt time.Time
		stopped := make(chan struct{})
		checkTime := map[string]time.Duration{"fast": time.Second, "slow": 4 * time.Second}
		check := func(ctx context.Context, target string) probe.Result {
			// The second check to start sends the stop, so both are sure to
			// be running at that moment.
			mu.Lock()
			started++
			if started == 2 {
				stoppedAt = time.Now()
				stop()
				close(stopped)
			}
			mu.Unlock()
			<-stopped
			time.Sleep(checkTime[target])
			return probe.Result{}
		}
		finishedAt := map[string]time.Time{}
		onResult := func(m Monitor, res probe.Result, at time.Time) { finishedAt[m.Target] = at }

		monitors := []Monitor{
			{Name: "fast", Target: "fast", Interval: 10 * time.Second},
			{Name: "slow", Target: "slow", Interval: 10 * time.Second},
		}
		Run(ctx, monitors, 2, check, onResult, nil)

		for target, want := range checkTime {
			if got := finishedAt[target].Sub(stoppedAt); got != want {
				t.Errorf("%s: finishedAt is %s after the stop, want %s", target, got, want)
			}
		}
	})
}

// changeRun runs the scheduler for 50s of fake time with one worker and no
// monitors to start with. At the given moments it sends a new monitor list,
// the way the dashboard does. It returns when each target was checked
// (seconds after start) and how many of its results reached onResult.
func changeRun(t *testing.T, changes map[time.Duration][]Monitor) (runs map[string][]int, delivered map[string]int) {
	t.Helper()
	runs, delivered = map[string][]int{}, map[string]int{}
	t0 := time.Now()
	var mu sync.Mutex
	check := func(ctx context.Context, target string) probe.Result {
		mu.Lock()
		runs[target] = append(runs[target], int(time.Since(t0)/time.Second))
		mu.Unlock()
		time.Sleep(time.Millisecond)
		return probe.Result{}
	}
	onResult := func(m Monitor, res probe.Result, at time.Time) { delivered[m.Target]++ }

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	ch := make(chan []Monitor)
	go func() {
		for _, at := range slices.Sorted(maps.Keys(changes)) {
			time.Sleep(at - time.Since(t0))
			ch <- changes[at]
		}
	}()
	Run(ctx, nil, 1, check, onResult, ch)
	return runs, delivered
}

func TestRunChanges(t *testing.T) {
	// Every row adds "site" at 5s, so its runs are known (5, 25, 45), and
	// changes the list at 20s. Checks take 1ms, so nothing is mid-check when
	// a change lands; TestRunStaleInFlight covers that.
	a := Monitor{Name: "site", Target: "a", Interval: 20 * time.Second}
	b := Monitor{Name: "site", Target: "b", Interval: 20 * time.Second} // a edited
	other := Monitor{Name: "other", Target: "x", Interval: 20 * time.Second}
	tests := []struct {
		name     string
		at20     []Monitor
		wantRuns map[string][]int
	}{
		{"add", []Monitor{a}, map[string][]int{"a": {5, 25, 45}}},
		{"delete", []Monitor{}, map[string][]int{"a": {5}}},
		// From the edit on only the new target runs, starting right away.
		{"edit", []Monitor{b}, map[string][]int{"a": {5}, "b": {20, 40}}},
		// A monitor that didn't change keeps its schedule when others do.
		{"others untouched", []Monitor{a, other}, map[string][]int{"a": {5, 25, 45}, "x": {20, 40}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				runs, delivered := changeRun(t, map[time.Duration][]Monitor{
					5 * time.Second:  {a},
					20 * time.Second: tt.at20,
				})
				if !maps.EqualFunc(runs, tt.wantRuns, slices.Equal) {
					t.Errorf("runs at = %v s, want %v", runs, tt.wantRuns)
				}
				// Every run's result reaches onResult.
				for target, want := range tt.wantRuns {
					if delivered[target] != len(want) {
						t.Errorf("%s: delivered %d results, want %d", target, delivered[target], len(want))
					}
				}
			})
		})
	}
}

func TestRunStaleInFlight(t *testing.T) {
	// The change arrives while the old version's check is running. Its
	// result comes back afterwards and must be dropped: not shown (it may be
	// for an old target) and not queued again (that would leave two copies).
	b := Monitor{Name: "site", Target: "b", Interval: 10 * time.Second}
	tests := []struct {
		name   string
		change []Monitor
		wantB  bool
	}{
		{"deleted", []Monitor{}, false},
		{"edited", []Monitor{b}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				runs := map[string]int{}
				ch := make(chan []Monitor)
				check := func(ctx context.Context, target string) probe.Result {
					mu.Lock()
					runs[target]++
					first := target == "a" && runs[target] == 1
					mu.Unlock()
					if first {
						ch <- tt.change
					}
					time.Sleep(5 * time.Second)
					return probe.Result{}
				}
				delivered := map[string]int{}
				onResult := func(m Monitor, res probe.Result, at time.Time) { delivered[m.Target]++ }

				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				Run(ctx, []Monitor{{Name: "site", Target: "a", Interval: 10 * time.Second}}, 1, check, onResult, ch)

				if runs["a"] != 1 || delivered["a"] != 0 {
					t.Errorf("old version: runs = %d, delivered = %d; want 1 run and its result dropped", runs["a"], delivered["a"])
				}
				if got := runs["b"] > 0; got != tt.wantB {
					t.Errorf("new version ran: %v, want %v", got, tt.wantB)
				}
			})
		})
	}
}

func TestRunChangeWhileBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// One worker stuck in a 15s check, and another monitor waiting for
		// it. A dashboard save must still go through at once, not after 15s.
		check := func(ctx context.Context, target string) probe.Result {
			time.Sleep(15 * time.Second)
			return probe.Result{}
		}
		monitors := []Monitor{
			{Name: "a", Target: "a", Interval: 10 * time.Second},
			{Name: "b", Target: "b", Interval: 10 * time.Second},
		}
		ctx, cancel := context.WithCancel(t.Context())
		ch := make(chan []Monitor)
		stopped := make(chan struct{})
		go func() {
			Run(ctx, monitors, 1, check, ignoreResult, ch)
			close(stopped)
		}()
		defer func() { cancel(); <-stopped }()

		// By 12s both first runs are due: one is checking, one is waiting.
		time.Sleep(12 * time.Second)
		sent := time.Now()
		ch <- monitors[:1]
		if d := time.Since(sent); d != 0 {
			t.Errorf("change took %s to be taken in, want no wait", d)
		}
	})
}

// Dragging a monitor to another spot must not check anything again, or drop
// the results of checks that are running.
func TestRosterReorder(t *testing.T) {
	a, b := Monitor{Name: "a", Interval: time.Minute}, Monitor{Name: "b", Interval: time.Minute}
	var r roster
	queued := r.update([]Monitor{a, b})
	if fresh := r.update([]Monitor{b, a}); len(fresh) != 0 {
		t.Errorf("a new order queued %v again", fresh)
	}
	for _, e := range queued {
		if !r.current(e) {
			t.Errorf("the running check of %s went stale", e.mon.Name)
		}
	}
}
