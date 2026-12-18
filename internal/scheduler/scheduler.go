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
// hands every result to onResult. Each list received on changes replaces the
// monitors from then on (the dashboard sends one after every save); a nil
// channel means the list never changes. It returns once the scheduler has
// stopped, every worker has finished, and every result has been handed over.
func Run(ctx context.Context, monitors []Monitor, workers int, check CheckFunc, onResult ResultFunc, changes <-chan []Monitor) {
	jobs := make(chan entry)
	// The loop reads results all the time, also while it waits for a free
	// worker, and after a stop they're read until the last worker is done.
	// So the buffer only smooths bursts; nothing relies on its size.
	done := make(chan result, workers)

	// Checks run on their own context, so a stop doesn't kill them mid-check.
	// They only get cancelled if they're still running after gracePeriod.
	checkCtx, cancelChecks := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelChecks()

	var wg sync.WaitGroup
	wg.Go(func() { runPool(checkCtx, workers, jobs, done, check) })

	l := &loop{jobs: jobs, done: done, changes: changes, onResult: onResult}
	now := time.Now()
	for _, e := range l.roster.update(monitors) {
		// Start each monitor at a random point within its interval, capped at
		// startSpread. Otherwise every monitor fires in the same second, then
		// nothing until the next round. nextRun counts from the planned time,
		// so they stay spread out.
		e.next = now.Add(rand.N(min(e.mon.Interval, startSpread)))
		heap.Push(&l.q, e)
	}
	l.run(ctx)

	// Stopped: no new checks start, and monitors still waiting in the queue are
	// dropped (they never started, so nothing is lost). Running checks get
	// gracePeriod to finish, then they're cancelled and come back as
	// UNKNOWN / CANCELED instead of a false DOWN.
	close(jobs)
	grace := time.AfterFunc(gracePeriod, cancelChecks)
	defer grace.Stop()

	// Log and hand over what finishes during the grace period, so no result
	// is lost. Results are read while the workers finish, not after: a
	// worker blocked on a full done would otherwise never finish, and
	// wg.Wait would never return. Results of deleted or edited monitors are
	// still dropped.
	go func() {
		wg.Wait()
		close(done)
	}()
	for r := range done {
		if l.roster.current(r.entry) {
			logResult(r)
			onResult(r.mon, r.res, r.finished)
		}
	}
}

// startSpread caps how far the first runs are spread at startup. A 1h
// monitor would otherwise wait up to an hour for its first result.
const startSpread = time.Minute

// gracePeriod is how long running checks get to finish after a stop. It has to
// be shorter than Docker's 10s, after which Docker kills the process outright.
const gracePeriod = 5 * time.Second

// logResult writes one line per finished check.
func logResult(r result) {
	slog.Info("check", "name", r.mon.Name, "status", r.res.Status, "reason", r.res.Reason, "latency", r.res.Latency, "lateness", r.lateness())
}

// loop is the scheduler's state. Only its own goroutine touches it, so it
// needs no locks: results and changes reach it through channels.
type loop struct {
	q        queue
	roster   roster
	jobs     chan<- entry
	done     <-chan result
	changes  <-chan []Monitor
	onResult ResultFunc

	// Lateness of every check that finished this minute, and how many runs
	// were skipped (see skips). All of it is cleared after each summary, so
	// memory stays bounded however long it runs.
	lateness                    []time.Duration
	skippedLate, skippedOverrun int
}

// run is the main loop. It hands each monitor to a worker when it's due,
// and puts it back in the queue with its next run time once the result is in.
func (l *loop) run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()

	for {
		// A nil channel never fires, so with an empty queue (every monitor is
		// out being checked) the loop just waits for results.
		var due <-chan time.Time
		if l.q.Len() > 0 {
			due = time.After(time.Until(l.q[0].next))
		}
		select {
		case <-ctx.Done():
			return
		case <-due:
			if !l.send(ctx, heap.Pop(&l.q).(entry)) {
				return
			}
		case <-tick.C:
			logLateness(l.lateness, l.skippedLate, l.skippedOverrun)
			// [:0] empties the slice but keeps its memory for the next minute.
			l.lateness = l.lateness[:0]
			l.skippedLate, l.skippedOverrun = 0, 0
		case r := <-l.done:
			l.finish(r)
		case list := <-l.changes:
			l.change(list)
		}
	}
}

// send hands e to a worker. It blocks while every worker is busy: that wait
// is the backpressure, which shows up as lateness and, once a monitor falls a
// whole interval behind, as skipped runs. Meanwhile it keeps taking results
// and changes, so a dashboard save never waits behind a 15s check. An entry
// deleted or edited during the wait is dropped. It returns false once ctx is
// cancelled.
func (l *loop) send(ctx context.Context, e entry) bool {
	for l.roster.current(e) {
		select {
		case l.jobs <- e:
			return true
		case r := <-l.done:
			l.finish(r)
		case list := <-l.changes:
			l.change(list)
		case <-ctx.Done():
			return false
		}
	}
	return true
}

// finish handles one finished check: hand it over and book the next run. A
// result of a monitor that was deleted or edited while it ran is dropped, so
// an old target's result never shows up under the new settings and the old
// version isn't queued again next to the new one.
func (l *loop) finish(r result) {
	if !l.roster.current(r.entry) {
		return
	}
	logResult(r)
	l.onResult(r.mon, r.res, r.finished)
	l.lateness = append(l.lateness, r.lateness())
	now := time.Now()
	late, overrun := skips(r.next, r.started, now, r.mon.Interval)
	l.skippedLate += late
	l.skippedOverrun += overrun
	r.next = nextRun(r.next, now, r.mon.Interval)
	heap.Push(&l.q, r.entry)
}

// change applies a new monitor list. New and edited monitors are checked
// right away, so the user sees a result just after saving. Their old queue
// entries, and those of deleted monitors, stay in the heap and are skipped
// when they come up: nothing has to be dug out of it.
func (l *loop) change(list []Monitor) {
	now := time.Now()
	for _, e := range l.roster.update(list) {
		e.next = now
		heap.Push(&l.q, e)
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
