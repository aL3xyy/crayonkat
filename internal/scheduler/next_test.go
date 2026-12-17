package scheduler

import (
	"testing"
	"time"
)

func TestNextRun(t *testing.T) {
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	const interval = 30 * time.Second

	tests := []struct {
		name        string
		now         time.Time
		want        time.Time
		wantSkipped int
	}{
		{"on time", base, base.Add(30 * time.Second), 0},
		{"2s late, no drift", base.Add(2 * time.Second), base.Add(30 * time.Second), 0},
		{"one full interval late", base.Add(30 * time.Second), base.Add(time.Minute), 1},
		{"missed 3 runs", base.Add(95 * time.Second), base.Add(2 * time.Minute), 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, skipped := nextRun(base, tt.now, interval)
			if !got.Equal(tt.want) || skipped != tt.wantSkipped {
				t.Errorf("nextRun(10:00:00, %s) = %s, %d skipped, want %s, %d skipped",
					tt.now.Format(time.TimeOnly), got.Format(time.TimeOnly), skipped,
					tt.want.Format(time.TimeOnly), tt.wantSkipped)
			}
		})
	}
}
