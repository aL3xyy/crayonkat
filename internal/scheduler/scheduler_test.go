package scheduler

import (
	"context"
	"fmt"
	"maps"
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
					{Target: "10s", Interval: 10 * time.Second},
					{Target: "30s", Interval: 30 * time.Second},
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
				Run(ctx, monitors, 2, check, onResult)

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
			monitors[i] = Monitor{Target: fmt.Sprint(i), Interval: 10 * time.Second}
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
		Run(ctx, monitors, 100, check, ignoreResult)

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

				Run(ctx, []Monitor{{Target: "a", Interval: time.Minute}}, 1, check, onResult)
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
			{Target: "fast", Interval: 10 * time.Second},
			{Target: "slow", Interval: 10 * time.Second},
		}
		Run(ctx, monitors, 2, check, onResult)

		for target, want := range checkTime {
			if got := finishedAt[target].Sub(stoppedAt); got != want {
				t.Errorf("%s: finishedAt is %s after the stop, want %s", target, got, want)
			}
		}
	})
}
