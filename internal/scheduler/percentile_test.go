package scheduler

import (
	"testing"
	"time"
)

func TestPercentile(t *testing.T) {
	// 100ms down to 1ms, so the input is out of order like real lateness values.
	var hundred []time.Duration
	for i := 100; i >= 1; i-- {
		hundred = append(hundred, time.Duration(i)*time.Millisecond)
	}
	ms := time.Millisecond

	tests := []struct {
		name   string
		values []time.Duration
		p      int
		want   time.Duration
	}{
		{"no values", nil, 99, 0},
		{"one value", []time.Duration{7 * ms}, 99, 7 * ms},
		{"p50 of 100", hundred, 50, 50 * ms},
		{"p99 of 100", hundred, 99, 99 * ms},
		{"p100 is the max", hundred, 100, 100 * ms},
		// Out-of-range p clamps to the ends instead of indexing out of bounds.
		{"p0 is the min", hundred, 0, 1 * ms},
		{"over 100 is the max", hundred, 150, 100 * ms},
		// With only 10 values, the top 1% is the single slowest one.
		{"p99 of 10 is the slowest", []time.Duration{5 * ms, 1 * ms, 9 * ms, 2 * ms, 8 * ms, 3 * ms, 7 * ms, 4 * ms, 6 * ms, 10 * ms}, 99, 10 * ms},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := percentile(tt.values, tt.p); got != tt.want {
				t.Errorf("percentile(p%d) = %s, want %s", tt.p, got, tt.want)
			}
		})
	}
}
