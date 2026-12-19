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
	sent func(history.OutageID, history.AlertKind)

	mu      sync.Mutex
	send    SendFunc              // nil while alerts are off.
	changed bool                  // send is new.
	events  []history.OutageEvent // Not looked at yet.
	failing error                 // Why the last try didn't work, nil if it did.

	wake   chan struct{} // Has room for one, so Notify never waits.
	stop   chan struct{}
	done   chan struct{}
	cancel context.CancelFunc // Breaks off a message that's being sent.
}

// SendFunc sends one message about all the outages, at least one.
type SendFunc func(ctx context.Context, due []history.OutageEvent) error

// Start starts an Alerter that's off until Use. It calls sent for every alert
// that went out. Call Stop at the end. ctx isn't used after it ends: the last
// alerts still have to go out when the program is asked to stop.
func Start(ctx context.Context, sent func(history.OutageID, history.AlertKind)) *Alerter {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	a := &Alerter{
		sent: sent,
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
	a.wakeUp()
}

// Use switches to another way to send, or turns alerts off with nil. Sites
// that are down right now and that nobody was told about are reported through
// it, and an alert that's waiting for its next try goes out right away.
func (a *Alerter) Use(send SendFunc) {
	a.mu.Lock()
	a.send, a.changed, a.failing = send, true, nil
	a.mu.Unlock()
	a.wakeUp()
}

// Failing returns why the last try to send an alert didn't work, or nil.
func (a *Alerter) Failing() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.failing
}

func (a *Alerter) wakeUp() {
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
			send, changed := a.update(open)
			if changed {
				timer, retry = nil, firstRetry
			}
			if send != nil && timer == nil && len(open.due()) > 0 {
				timer = time.After(batchFor)
			}
		case <-timer:
			timer = nil
			send, changed := a.update(open)
			if changed {
				retry = firstRetry
			}
			wait, err := a.sendDue(ctx, send, open, retry)
			a.setFailing(err)
			if err != nil {
				slog.Error("alert not sent, trying again", "in", wait.Round(time.Second), "err", err)
				timer = time.After(wait)
				retry = min(2*retry, lastRetry)
				continue
			}
			retry = firstRetry
		case <-a.stop:
			send, _ := a.update(open)
			if _, err := a.sendDue(ctx, send, open, 0); err != nil {
				slog.Error("last alerts not sent, trying again after the next start", "err", err)
			}
			return
		}
	}
}

// update takes in what happened since the last time, and returns how to send
// and if that's new. While alerts are off, an outage that's over is dropped,
// or turning them on would report old ones.
func (a *Alerter) update(open outages) (send SendFunc, changed bool) {
	a.mu.Lock()
	events := a.events
	send, changed = a.send, a.changed
	a.events, a.changed = nil, false
	a.mu.Unlock() // sent locks the history, which calls Notify while locked.

	open.apply(events)
	if send != nil {
		return send, changed
	}
	for id, ev := range open {
		if ev.End.IsZero() {
			continue
		}
		if ev.DownSent {
			a.sent(id, history.RecoveredAlert)
		}
		delete(open, id)
	}
	return nil, changed
}

// setFailing notes how the last try went, unless the way to send was changed
// meanwhile.
func (a *Alerter) setFailing(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.changed {
		a.failing = err
	}
}

// sendDue sends one message about everything that's due. If that fails, it
// returns how long to wait, which is retry or whatever the receiver asked for.
func (a *Alerter) sendDue(ctx context.Context, send SendFunc, open outages, retry time.Duration) (wait time.Duration, err error) {
	due := open.due()
	if len(due) == 0 || send == nil {
		return 0, nil
	}
	if err := send(ctx, due); err != nil {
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
