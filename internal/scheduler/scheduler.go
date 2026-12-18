package scheduler

import (
	"container/heap"
	"context"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/stats"
)

// ResultFunc receives every finished check, with the time it finished.
//
// It must not block. It's called from the scheduler's only goroutine, the one
// that hands out every job, so anything slow in it (a network call, a full
// channel) freezes all scheduling and shows up as false lateness. Slow work
// belongs on its own goroutine, fed through a non-blocking send.
type ResultFunc func(m Monitor, res probe.Result, finishedAt time.Time)

// Run checks every monitor on its own interval until ctx is cancelled, and
// hands every result to onResult. It returns once the scheduler has stopped,
// every worker has finished, and every result has been handed over.
func Run(ctx context.Context, monitors []Monitor, workers int, check CheckFunc, onResult ResultFunc) {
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
	schedule(ctx, &q, jobs, done, onResult)

	// Stopped: no new checks start, and monitors still waiting in the queue are
	// dropped (they never started, so nothing is lost). Running checks get
	// gracePeriod to finish, then they're cancelled and come back as
	// UNKNOWN / CANCELED instead of a false DOWN.
	close(jobs)
	grace := time.AfterFunc(gracePeriod, cancelChecks)
	defer grace.Stop()
	wg.Wait()

	// Log and hand over what finished during the grace period, so no result
	// is lost.
	close(done)
	for r := range done {
		logResult(r)
		onResult(r.mon, r.res, r.finished)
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
func schedule(ctx context.Context, q *queue, jobs chan<- entry, done <-chan result, onResult ResultFunc) {
	// Lateness of every check that finished this minute, and how many runs were
	// skipped (see skips). All of it is cleared after each summary, so memory
	// stays bounded however long it runs.
	var lateness []time.Duration
	var skippedLate, skippedOverrun int
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()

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
			// it shows up as lateness, and once a monitor falls a whole
			// interval behind, as skipped runs.
			select {
			case jobs <- e:
			case <-ctx.Done():
				return
			}
		case <-tick.C:
			logLateness(lateness, skippedLate, skippedOverrun)
			// [:0] empties the slice but keeps its memory for the next minute.
			lateness = lateness[:0]
			skippedLate, skippedOverrun = 0, 0
		case r := <-done:
			logResult(r)
			onResult(r.mon, r.res, r.finished)
			lateness = append(lateness, r.lateness())
			now := time.Now()
			late, overrun := skips(r.next, r.started, now, r.mon.Interval)
			skippedLate += late
			skippedOverrun += overrun
			r.next = nextRun(r.next, now, r.mon.Interval)
			heap.Push(q, r.entry)
		}
	}
}

// logLateness writes one summary line per minute. At thousands of monitors the
// per-check lines are too many to read; this line is where p99 comes from.
// Skipped runs go on the same line because p99 alone looks fine while runs
// are being dropped: it only covers checks that ran. skipped_late above 0
// means the pool is behind; skipped_overrun only means some target is slow.
func logLateness(l []time.Duration, skippedLate, skippedOverrun int) {
	slog.Info("lateness", "count", len(l), "skipped_late", skippedLate, "skipped_overrun", skippedOverrun,
		"p50", stats.Percentile(l, 50), "p99", stats.Percentile(l, 99), "max", stats.Percentile(l, 100))
}
