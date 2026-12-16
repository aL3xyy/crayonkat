package scheduler

import (
	"container/heap"
	"context"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"
)

// Run checks every monitor on its own interval until ctx is cancelled.
// It returns once the scheduler has stopped and every worker has finished.
func Run(ctx context.Context, monitors []Monitor, workers int, check CheckFunc) {
	jobs := make(chan entry)
	// A monitor goes back into the queue only after its result comes in, so at
	// most one check per monitor is ever in flight. That means done never holds
	// more than len(monitors) results, and workers never get stuck sending to it.
	done := make(chan result, len(monitors))

	// Checks run on their own context, so a stop doesn't kill them mid-check.
	// They only get cancelled if they're still running after gracePeriod.
	checkCtx, cancelChecks := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelChecks()

	var wg sync.WaitGroup
	wg.Go(func() { runPool(checkCtx, workers, jobs, done, check) })

	var q queue
	now := time.Now()
	for _, m := range monitors {
		// Start each monitor at a random point within its interval. Otherwise
		// every monitor fires in the same second, then nothing until the next
		// round. nextRun counts from the planned time, so they stay spread out.
		heap.Push(&q, entry{mon: m, next: now.Add(rand.N(m.Interval))})
	}
	schedule(ctx, &q, jobs, done)

	// Stopped: no new checks start, and monitors still waiting in the queue are
	// dropped (they never started, so nothing is lost). Running checks get
	// gracePeriod to finish, then they're cancelled and come back as
	// UNKNOWN / CANCELED instead of a false DOWN.
	close(jobs)
	grace := time.AfterFunc(gracePeriod, cancelChecks)
	defer grace.Stop()
	wg.Wait()

	// Log what finished during the grace period, so no result is lost.
	close(done)
	for r := range done {
		logResult(r)
	}
}

// gracePeriod is how long running checks get to finish after a stop. It has to
// be shorter than Docker's 10s, after which Docker kills the process outright.
const gracePeriod = 5 * time.Second

// logResult writes one line per finished check.
func logResult(r result) {
	slog.Info("check", "name", r.mon.Name, "status", r.res.Status, "reason", r.res.Reason, "latency", r.res.Latency, "lateness", r.lateness())
}

// schedule is the main loop. It hands each monitor to a worker when it's due,
// and puts it back in the queue with its next run time once the result is in.
func schedule(ctx context.Context, q *queue, jobs chan<- entry, done <-chan result) {
	for {
		// A nil channel never fires, so with an empty queue (every monitor is
		// out being checked) the loop just waits for results.
		var due <-chan time.Time
		if q.Len() > 0 {
			due = time.After(time.Until((*q)[0].next))
		}
		select {
		case <-ctx.Done():
			return
		case <-due:
			e := heap.Pop(q).(entry)
			// Blocks while every worker is busy. That wait is the backpressure:
			// it shows up as lateness instead of checks being dropped.
			select {
			case jobs <- e:
			case <-ctx.Done():
				return
			}
		case r := <-done:
			logResult(r)
			r.next = nextRun(r.next, time.Now(), r.mon.Interval)
			heap.Push(q, r.entry)
		}
	}
}
