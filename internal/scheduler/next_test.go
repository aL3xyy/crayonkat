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
