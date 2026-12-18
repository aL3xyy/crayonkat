package scheduler

import (
	"context"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// CheckFunc runs one check. The pool takes it as a parameter, so tests can
// pass a fake one that needs no network.
type CheckFunc func(ctx context.Context, target string) probe.Result

// result is a finished check, with the entry it came from. The scheduler
// needs that entry to book the next run.
type result struct {
	entry
	started  time.Time // when a worker actually began the check
	finished time.Time // when the check ended, not when the scheduler read it
	res      probe.Result
}

// lateness is how long the check started after it was planned. It counts from
// the planned time, not from when a worker freed up, so time spent waiting for
// a busy pool shows up here instead of being hidden.
func (r result) lateness() time.Duration {
	return r.started.Sub(r.next)
}

// runPool starts a fixed number of workers that take entries from jobs, run
// their checks and send the results to done. A fixed pool caps how many checks
// run at once, so overload shows up as lateness instead of a crash. It returns
// once jobs is closed and every worker has finished.
func runPool(ctx context.Context, workers int, jobs <-chan entry, done chan<- result, check CheckFunc) {
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for e := range jobs {
				// Read the clock before the check runs, or this would be the finish time.
				started := time.Now()
				res := runCheck(ctx, e, check)
				done <- result{entry: e, started: started, finished: time.Now(), res: res}
			}
		})
	}
	wg.Wait()
}

// maxTimeout caps every check, matching the probe CLI. The requirements call a
// target that takes longer than this DOWN.
const maxTimeout = 15 * time.Second

// runCheck runs one check with a maxTimeout deadline. Without it, a target
// that never answers would hold a worker forever. The deadline is the same on
// every monitor, even a 10s one: cutting at the interval would turn a slow
// 10–15s answer into DOWN instead of DEGRADED. A check that overruns its slot
// is fine, nextRun skips to the next free one. It's its own function so the
// deferred cancel runs after every check, not only when the worker stops.
func runCheck(ctx context.Context, e entry, check CheckFunc) probe.Result {
	ctx, cancel := context.WithTimeout(ctx, maxTimeout)
	defer cancel()
	return check(ctx, e.mon.Target)
}
