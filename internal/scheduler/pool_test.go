package scheduler

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

func TestRunPool(t *testing.T) {
	tests := []struct {
		name                    string
		workers, jobs, wantPeak int
	}{
		{"one worker", 1, 5, 1},
		{"more jobs than workers", 3, 10, 3},
		{"more workers than jobs", 10, 3, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Fake time: the 1s sleep in check takes no real time.
			synctest.Test(t, func(t *testing.T) {
				// peak is the most checks running at once. The pool must keep it
				// at or under the worker count.
				var mu sync.Mutex
				running, peak := 0, 0
				check := func(ctx context.Context, target string) probe.Result {
					mu.Lock()
					running++
					peak = max(peak, running)
					mu.Unlock()
					time.Sleep(time.Second)
					mu.Lock()
					running--
					mu.Unlock()
					return probe.Result{}
				}

				// Both channels have room for every job, so nothing waits on the test.
				jobs := make(chan entry, tt.jobs)
				done := make(chan result, tt.jobs)
				for range tt.jobs {
					jobs <- entry{}
				}
				close(jobs)
				runPool(t.Context(), tt.workers, jobs, done, check)

				if len(done) != tt.jobs {
					t.Errorf("results = %d, want %d", len(done), tt.jobs)
				}
				if peak != tt.wantPeak {
					t.Errorf("peak running = %d, want %d", peak, tt.wantPeak)
				}
			})
		})
	}
}

func TestRunPoolTimeout(t *testing.T) {
	// Every check gets 15s, even on a 10s monitor. Cutting it at the interval
	// would turn a slow 10–15s answer into DOWN/TIMEOUT instead of DEGRADED/SLOW.
	tests := []struct {
		name           string
		interval, want time.Duration
	}{
		{"short interval", 10 * time.Second, 15 * time.Second},
		{"long interval", time.Minute, 15 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// A target that never answers: the check only ends when its ctx does.
				check := func(ctx context.Context, target string) probe.Result {
					<-ctx.Done()
					return probe.Result{}
				}
				jobs := make(chan entry, 1)
				done := make(chan result, 1)
				jobs <- entry{mon: Monitor{Interval: tt.interval}}
				close(jobs)

				start := time.Now()
				runPool(t.Context(), 1, jobs, done, check)
				if got := time.Since(start); got != tt.want {
					t.Errorf("check ran for %s, want %s", got, tt.want)
				}
			})
		})
	}
}

func TestRunPoolLateness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Three checks all due right now, one worker, each check takes 1s. The
		// second has to wait 1s for the worker and the third 2s. That wait is
		// lateness, and it's the number Phase 2 measures.
		check := func(ctx context.Context, target string) probe.Result {
			time.Sleep(time.Second)
			return probe.Result{}
		}
		planned := time.Now()
		jobs := make(chan entry, 3)
		done := make(chan result, 3)
		for range 3 {
			jobs <- entry{mon: Monitor{Interval: time.Minute}, next: planned}
		}
		close(jobs)
		runPool(t.Context(), 1, jobs, done, check)
		close(done)

		var got []time.Duration
		for r := range done {
			got = append(got, r.lateness())
		}
		want := []time.Duration{0, time.Second, 2 * time.Second}
		if !slices.Equal(got, want) {
			t.Errorf("lateness = %v, want %v", got, want)
		}
	})
}
