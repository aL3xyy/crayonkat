// Package alert tells people when a site goes down and when it's back.
package alert

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
)

const (
	// When the network has a problem, many sites go down within seconds.
	// Waiting a little puts them in one message.
	batchFor = 5 * time.Second
	// The pause after a failed try doubles from here to there.
	firstRetry, lastRetry = 5 * time.Second, 5 * time.Minute
)

// Alerter sends alerts in the background. An alert that can't be sent is
// tried again until it works: when the network at home is down, every site
// looks down and no alert gets out, and those are the ones that matter.
type Alerter struct {
	send func(ctx context.Context, text string) error
	sent func(history.OutageID, history.AlertKind)

	mu     sync.Mutex
	events []history.OutageEvent // Not looked at yet.

	wake   chan struct{} // Has room for one, so Notify never waits.
	stop   chan struct{}
	done   chan struct{}
	cancel context.CancelFunc // Breaks off a message that's being sent.
}

// Start starts an Alerter. It calls sent for every alert that went out. Call
// Stop at the end. ctx isn't used after it ends: the last alerts still have
// to go out when the program is asked to stop.
func Start(ctx context.Context, send func(ctx context.Context, text string) error, sent func(history.OutageID, history.AlertKind)) *Alerter {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	a := &Alerter{
		send: send, sent: sent,
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
		cancel: cancel,
	}
	go a.run(ctx)
	return a
}

// Notify takes an outage that started or ended. It never waits.
func (a *Alerter) Notify(ev history.OutageEvent) {
	a.mu.Lock()
	a.events = append(a.events, ev)
	a.mu.Unlock()
	select {
	case a.wake <- struct{}{}:
	default: // It's already awake.
	}
}

// Stop tries once more to send what's waiting. When ctx ends first, the try
// is broken off. What wasn't sent is picked up after the next start. Call it
// once.
func (a *Alerter) Stop(ctx context.Context) {
	defer a.cancel()
	close(a.stop)
	select {
	case <-a.done:
	case <-ctx.Done():
		a.cancel()
		<-a.done
	}
}

func (a *Alerter) run(ctx context.Context) {
	defer close(a.done)
	open := make(outages)
	var timer <-chan time.Time // Set while something waits to be sent.
	retry := firstRetry
	for {
		select {
		case <-a.wake:
			open.apply(a.take())
			if timer == nil && len(open.due()) > 0 {
				timer = time.After(batchFor)
			}
		case <-timer:
			timer = nil
			open.apply(a.take())
			wait, err := a.sendDue(ctx, open, retry)
			if err != nil {
				slog.Error("alert not sent, trying again", "in", wait.Round(time.Second), "err", err)
				timer = time.After(wait)
				retry = min(2*retry, lastRetry)
				continue
			}
			retry = firstRetry
		case <-a.stop:
			open.apply(a.take())
			if _, err := a.sendDue(ctx, open, 0); err != nil {
				slog.Error("last alerts not sent, trying again after the next start", "err", err)
			}
			return
		}
	}
}

func (a *Alerter) take() []history.OutageEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	events := a.events
	a.events = nil
	return events
}

// sendDue sends one message about everything that's due. If that fails, it
// returns how long to wait, which is retry or whatever the receiver asked for.
func (a *Alerter) sendDue(ctx context.Context, open outages, retry time.Duration) (wait time.Duration, err error) {
	due := open.due()
	if len(due) == 0 {
		return 0, nil
	}
	if err := a.send(ctx, message(due, time.Now())); err != nil {
		var we *WaitError
		if errors.As(err, &we) {
			return max(retry, we.For), err
		}
		// Up to a quarter more, so many CrayonKats don't all come back at once.
		return retry + rand.N(retry/4+1), err
	}
	for _, o := range due {
		if !o.DownSent {
			a.sent(o.ID, history.DownAlert)
		}
		if !o.End.IsZero() {
			a.sent(o.ID, history.RecoveredAlert)
		}
	}
	open.markSent(due)
	return 0, nil
}

// outages are the ones that still need an alert, now or when they end.
type outages map[history.OutageID]history.OutageEvent

func (o outages) apply(events []history.OutageEvent) {
	for _, ev := range events {
		if ev.Removed {
			delete(o, ev.ID)
			continue
		}
		// The end of an outage doesn't say if the first alert went out.
		ev.DownSent = ev.DownSent || o[ev.ID].DownSent
		o[ev.ID] = ev
	}
}

// due returns the outages someone has to hear about, oldest first.
func (o outages) due() []history.OutageEvent {
	var due []history.OutageEvent
	for ev := range maps.Values(o) {
		if !ev.DownSent || !ev.End.IsZero() {
			due = append(due, ev)
		}
	}
	slices.SortFunc(due, func(a, b history.OutageEvent) int {
		return cmp.Or(a.Start.Compare(b.Start), cmp.Compare(a.Name, b.Name))
	})
	return due
}

// markSent keeps the ones that are still down, for the second alert.
func (o outages) markSent(due []history.OutageEvent) {
	for _, ev := range due {
		if !ev.End.IsZero() {
			delete(o, ev.ID)
			continue
		}
		ev.DownSent = true
		o[ev.ID] = ev
	}
}
