package scheduler

import (
	"testing"
	"time"
)

func TestNextRun(t *testing.T) {
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	const interval = 30 * time.Second

	tests := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{"on time", base, base.Add(30 * time.Second)},
		{"2s late, no drift", base.Add(2 * time.Second), base.Add(30 * time.Second)},
		{"one full interval late", base.Add(30 * time.Second), base.Add(time.Minute)},
		{"missed 3 runs", base.Add(95 * time.Second), base.Add(2 * time.Minute)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := nextRun(base, tt.now, interval)
			if !got.Equal(tt.want) {
				t.Errorf("nextRun(10:00:00, %s) = %s, want %s",
					tt.now.Format(time.TimeOnly), got.Format(time.TimeOnly), tt.want.Format(time.TimeOnly))
			}
		})
	}
}

func TestSkips(t *testing.T) {
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	const interval = 10 * time.Second
	at := func(s int) time.Time { return base.Add(time.Duration(s) * time.Second) }

	tests := []struct {
		name                  string
		started, finished     time.Time
		wantLate, wantOverrun int
	}{
		{"on time and quick", at(0), at(2), 0, 0},
		// The pool was a whole interval behind before the check even started.
		{"started late", at(12), at(13), 1, 0},
		// A dead site on a 10s monitor: the 15s timeout runs past the next slot.
		// The scheduler is fine; the target is the problem.
		{"check ran long", at(0), at(15), 0, 1},
		{"both", at(12), at(27), 1, 1},
		// Started 9s late and took 2s, so it ends past the 10s slot. The check
		// itself was quick; the late start lost the slot. Seen in the 10k load
		// test, where this was miscounted as overrun.
		{"late start, quick check", at(9), at(11), 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			late, overrun := skips(base, tt.started, tt.finished, interval)
			if late != tt.wantLate || overrun != tt.wantOverrun {
				t.Errorf("skips() = %d late, %d overrun, want %d, %d", late, overrun, tt.wantLate, tt.wantOverrun)
			}
		})
	}
}
