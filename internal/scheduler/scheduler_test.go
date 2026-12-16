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

				ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
				defer cancel()
				Run(ctx, monitors, 2, check)

				if !maps.Equal(runs, tt.want) {
					t.Errorf("runs = %v, want %v", runs, tt.want)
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
		Run(ctx, monitors, 100, check)

		if len(starts) < 90 {
			t.Errorf("100 monitors started at only %d different times, want them spread out", len(starts))
		}
	})
}
