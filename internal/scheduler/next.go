package scheduler

import "time"

// nextRun returns when a monitor runs next, given when its last run was planned,
// and how many runs it skipped to get there. It counts from the planned time,
// not the actual start, so small delays don't add up into drift. Runs missed
// while the scheduler was busy are skipped, not caught up, since a burst of old
// checks would only make everything else late. The skipped count is returned
// so that gets reported: lateness only covers checks that actually ran.
func nextRun(planned, now time.Time, interval time.Duration) (time.Time, int) {
	missed := int64(now.Sub(planned) / interval)
	return planned.Add(time.Duration(missed+1) * interval), int(missed)
}
