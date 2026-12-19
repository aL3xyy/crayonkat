package scheduler

import (
	"testing"
	"time"
)

func TestRecent(t *testing.T) {
	m := Monitor{Interval: 30 * time.Second}
	tests := []struct {
		name string
		age  time.Duration
		want bool
	}{
		{"just finished", 0, true},
		{"one run missing", 40 * time.Second, true},
		{"on the edge", 75 * time.Second, true},
		{"two runs missing", 76 * time.Second, false},
		// The clock was set back a little, or a lot.
		{"a moment ahead", -time.Second, true},
		{"far ahead", -time.Hour, false},
	}
	now := time.Now()
	for _, tt := range tests {
		if got := m.Recent(now.Add(-tt.age), now); got != tt.want {
			t.Errorf("%s: Recent = %v, want %v", tt.name, got, tt.want)
		}
	}
}
