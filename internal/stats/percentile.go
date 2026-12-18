// Package stats holds small number helpers shared by the scheduler and the
// status page.
package stats

import (
	"slices"
	"time"
)

// Percentile returns the p-th percentile of values using the nearest-rank
// method: the smallest value that at least p% of values are at or under.
// An empty list returns 0, so callers with no data need no special case.
// p is clamped to 0–100, so p0 is the smallest value and p100 the largest.
func Percentile(values []time.Duration, p int) time.Duration {
	if len(values) == 0 {
		return 0
	}
	// Sorted works on a copy, so the caller's slice keeps its order.
	sorted := slices.Sorted(slices.Values(values))
	// Rank is ceil(n*p/100), done in integers. With floats 0.99*100 isn't
	// exactly 99, which can land one spot off. The -1 turns rank into an index,
	// and the clamp keeps a p under 1 or over 100 inside the slice.
	i := (len(sorted)*p+99)/100 - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}
