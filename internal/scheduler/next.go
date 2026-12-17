package scheduler

import "time"

// nextRun returns when a monitor runs next, given when its last run was planned.
// It counts from the planned time, not the actual start, so small delays don't
// add up into drift. Runs missed while the scheduler was busy are skipped, not
// caught up, since a burst of old checks would only make everything else late.
func nextRun(planned, now time.Time, interval time.Duration) time.Time {
	missed := int64(now.Sub(planned) / interval)
	return planned.Add(time.Duration(missed+1) * interval)
}

// skips counts the runs nextRun will skip for a check that finished, split by
// cause. late is slots that passed before the check started: the pool was
// behind. overrun is slots that passed while it ran: the target was slow or
// dead. Only late means the scheduler needs more workers, so they're kept apart.
func skips(planned, started, finished time.Time, interval time.Duration) (late, overrun int) {
	total := int(finished.Sub(planned) / interval)
	late = int(started.Sub(planned) / interval)
	return late, total - late
}
