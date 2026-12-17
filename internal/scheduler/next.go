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
// cause. overrun is how many whole intervals the check itself ran: the target
// was slow or dead. late is the rest, lost because the check started late: the
// pool was behind. Only late means the scheduler needs more workers, so
// they're kept apart. Overrun comes from the check's own duration, so a quick
// check that started late and ended just past a slot still counts as late.
func skips(planned, started, finished time.Time, interval time.Duration) (late, overrun int) {
	total := int(finished.Sub(planned) / interval)
	overrun = int(finished.Sub(started) / interval)
	return total - overrun, overrun
}
