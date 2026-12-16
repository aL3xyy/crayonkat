package scheduler

import (
	"context"
	"maps"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

func TestRun(t *testing.T) {
	// Each row runs two monitors (every 10s and every 30s) for 55s of fake time
	// and counts how often each one was checked.
	tests := []struct {
		name      string
		checkTime time.Duration
		want      map[string]int
	}{
		// Runs at 0, 10, 20, 30, 40, 50 and at 0, 30.
		{"on schedule", time.Second, map[string]int{"10s": 6, "30s": 2}},
		// A 25s check on a 10s monitor must not overlap itself: runs at 0 and 30 only.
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

				ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
				defer cancel()
				Run(ctx, monitors, 2, check)

				if !maps.Equal(runs, tt.want) {
					t.Errorf("runs = %v, want %v", runs, tt.want)
				}
			})
		})
	}
}
