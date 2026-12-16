package scheduler

import (
	"context"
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
	// A check gets its interval or 15s, whichever is shorter.
	tests := []struct {
		name           string
		interval, want time.Duration
	}{
		{"short interval", 10 * time.Second, 10 * time.Second},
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
