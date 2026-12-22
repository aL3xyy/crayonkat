package connection

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/servers"
)

const (
	// tryNearest is how many servers get the long test. The ones further away
	// would lose anyway.
	tryNearest = 8
	tryPings   = 20
	tryEvery   = 500 * time.Millisecond
	// tryFind and tryFor limit both rounds, for when nothing answers. A
	// normal test takes 10 seconds after the first round.
	tryFind = 5 * time.Second
	tryFor  = 12 * time.Second
	// tryWait is how long it waits for another test or the picker. One that
	// was closed ends with the ping it waits for.
	tryWait = 2 * time.Second

	// SmoothUnder and PlayableUnder are pings. The page colors them the same way.
	SmoothUnder   = 70 * time.Millisecond
	PlayableUnder = 120 * time.Millisecond
)

// ErrNoneAnswered means not a single server of the game answered.
var ErrNoneAnswered = errors.New("none of these servers answered")

// ErrBusy means another test, or the picker, is pinging the servers.
var ErrBusy = errors.New("the servers are being pinged already")

// Play is how a game would feel on a server, as far as the connection goes.
type Play int

const (
	Smooth Play = iota
	Playable
	Laggy
)

func (p Play) String() string { return [...]string{"Smooth", "Playable", "Laggy"}[p] }

// Trial is how one server did in a test.
type Trial struct {
	Server  servers.Server
	Numbers Numbers
	Play    Play
}

// Try tests the servers of a game: first a ping to each one, then 20 to each
// of the nearest. The best comes first.
func (w *Watch) Try(ctx context.Context, list []servers.Server) ([]Trial, error) {
	wait, cancel := context.WithTimeout(ctx, tryWait)
	defer cancel()
	select {
	case w.trying <- struct{}{}:
		defer func() { <-w.trying }()
	case <-wait.Done():
		return nil, cmp.Or(ctx.Err(), ErrBusy)
	}
	done, err := w.oneSweep(wait)
	if err != nil {
		return nil, cmp.Or(ctx.Err(), ErrBusy)
	}
	found, err := w.whoAnswers(ctx, list)
	done() // Before the long round, so the picker doesn't wait for that.
	if err != nil {
		return nil, err
	}
	near := slices.DeleteFunc(slices.Clone(list), func(s servers.Server) bool { _, ok := found[s.ID]; return !ok })
	if len(near) == 0 {
		return nil, cmp.Or(ctx.Err(), ErrNoneAnswered)
	}
	slices.SortStableFunc(near, func(a, b servers.Server) int { return cmp.Compare(found[a.ID].rtt, found[b.ID].rtt) })
	near = near[:min(len(near), tryNearest)]

	run, cancel := context.WithTimeout(ctx, tryFor)
	defer cancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	trials, errs := make([]Trial, len(near)), make([]error, len(near))
	for i, s := range near {
		p, err := w.open()
		if err != nil {
			cancel() // Ends the ones that run already.
			return nil, err
		}
		wg.Go(func() {
			defer p.Close()
			// Spread out, so they don't leave as a burst.
			wait := time.Duration(i) * tryEvery / time.Duration(len(near))
			var pings []Ping
			for len(pings) < tryPings {
				select {
				case <-run.Done():
				case <-time.After(wait):
				}
				if run.Err() != nil {
					break
				}
				sent := time.Now()
				one, err := outcome(w.asking.ping(p, found[s.ID].addr))
				if err != nil {
					errs[i] = err
					return
				}
				pings = append(pings, one)
				wait = tryEvery - time.Since(sent)
			}
			trials[i] = Trial{Server: s, Numbers: Sum(pings), Play: rate(pings)}
		})
	}
	wg.Wait()
	if err := cmp.Or(ctx.Err(), errors.Join(errs...)); err != nil {
		return nil, err
	}
	slices.SortStableFunc(trials, func(a, b Trial) int {
		return cmp.Or(cmp.Compare(a.Play, b.Play), cmp.Compare(a.Numbers.forSorting(), b.Numbers.forSorting()))
	})
	return trials, nil
}

// forSorting is the average ping. Without a single answer that's 0, which
// would look like the best of all.
func (n Numbers) forSorting() time.Duration {
	if n.Average == 0 {
		return time.Hour
	}
	return n.Average
}

// whoAnswers asks the ones that stay silent a second time. One lost ping
// mustn't hide the nearest server from someone who loses some.
func (w *Watch) whoAnswers(ctx context.Context, list []servers.Server) (map[string]answer, error) {
	ctx, cancel := context.WithTimeout(ctx, tryFind)
	defer cancel()
	found, err := w.askAll(ctx, list)
	if err != nil {
		return nil, err
	}
	silent := slices.DeleteFunc(slices.Clone(list), func(s servers.Server) bool { _, ok := found[s.ID]; return ok })
	again, err := w.askAll(ctx, silent)
	maps.Copy(found, again)
	return found, err
}

// rate puts the ping on top of what the boxes look at. A steady connection
// to the other side of the world is still a slow one.
func rate(pings []Ping) Play {
	n, state := Sum(pings), judge(pings, true)
	average := n.Average.Round(time.Millisecond) // What the page shows.
	switch {
	case n.Average == 0, state == Bad, state == Offline, average >= PlayableUnder:
		return Laggy
	case state == Unstable, average >= SmoothUnder:
		return Playable
	}
	return Smooth
}
