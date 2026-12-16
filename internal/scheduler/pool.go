package scheduler

import (
	"context"
	"sync"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// checkFunc runs one check. The pool takes it as a parameter, so tests can
// pass a fake one that needs no network.
type checkFunc func(ctx context.Context, target string) probe.Result

// result is a finished check, with the entry it came from. The scheduler
// needs that entry to book the next run.
type result struct {
	entry
	res probe.Result
}

// runPool starts a fixed number of workers that take entries from jobs, run
// their checks and send the results to done. A fixed pool caps how many checks
// run at once, so overload shows up as lateness instead of a crash. It returns
// once jobs is closed and every worker has finished.
func runPool(ctx context.Context, workers int, jobs <-chan entry, done chan<- result, check checkFunc) {
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for e := range jobs {
				done <- result{entry: e, res: check(ctx, e.mon.Target)}
			}
		})
	}
	wg.Wait()
}
