package connection

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/probe"
)

// checkPings is how many pings have to stay without an answer before a server
// counts as silent. One lost ping is normal.
const checkPings = 4

// CanPing says if this machine can send pings at all.
func (w *Watch) CanPing() bool {
	p, err := w.open()
	if err != nil {
		return false
	}
	p.Close()
	return true
}

// Check is a monitor's check of a game server, target is like game://cs2-bom2.
// It works while the watch is off too.
func (w *Watch) Check(ctx context.Context, target string) probe.Result {
	// Everything that isn't the server's fault stays UNKNOWN.
	res := probe.Result{Target: target, Status: probe.StatusUnknown, Reason: probe.ReasonOther}
	id := strings.TrimPrefix(target, probe.GameScheme)
	p, err := w.open()
	if err != nil {
		res.Err = fmt.Errorf("ping: %w", err)
		return res
	}
	defer p.Close()
	w.refresh(ctx, id)
	s, ok := w.known.Find(id)
	switch {
	case !ok:
		res.Err = fmt.Errorf("%q isn't in the list of game servers", id)
		return res
	case len(s.Addresses) == 0:
		res.Err = ErrNoAddress
		return res
	}

	start := time.Now()
	for i := range checkPings {
		if ctx.Err() != nil {
			break
		}
		reply, err := w.asking.ping(p, s.Addresses[i%min(2, len(s.Addresses))])
		switch {
		case err == nil:
			res.Status, res.Reason, res.Latency, res.Err = probe.StatusUp, "", reply.RTT, nil
			return res
		case errors.Is(err, ping.ErrNoNetwork):
			res.Reason, res.Err = probe.ReasonNoInternet, err
			return res
		case !errors.Is(err, ping.ErrNoAnswer):
			res.Err = err
			return res
		}
		res.Err = err
	}
	// A stand-in belongs to someone else, so the game may be fine.
	silent := !s.StandIn && w.pingsGetOut(p)
	res.Latency = time.Since(start)
	switch {
	case ctx.Err() != nil: // Stopped meanwhile, so nobody waited for all the answers.
		res.Reason, res.Err = probe.ReasonCanceled, ctx.Err()
	case silent:
		res.Status, res.Reason = probe.StatusDown, probe.ReasonTimeout
	default:
		res.Reason = probe.ReasonNoPing
	}
	return res
}

// pingsGetOut says if anything on the internet answers a ping. Some offices,
// hotels and VPNs block them all, and every game server would look down there.
func (w *Watch) pingsGetOut(p pinger) bool {
	return slices.ContainsFunc(internetHosts, func(a netip.Addr) bool {
		_, err := w.asking.ping(p, a)
		return err == nil
	})
}

// refresh looks up new addresses, for when the watch is off and doesn't. At
// most once an hour, however many checks there are: it's 40 requests. If it
// fails, the old addresses stay in use. A server without any can't be checked
// at all, so that one tries again sooner.
func (w *Watch) refresh(ctx context.Context, id string) {
	wait := time.Hour
	if s, ok := w.known.Find(id); ok && len(s.Addresses) == 0 {
		wait = 5 * time.Minute
	}
	now, last := w.now(), w.refreshed.Load()
	if now.Sub(time.Unix(last, 0)).Abs() < wait || !w.refreshed.CompareAndSwap(last, now.Unix()) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := w.known.Refresh(ctx); err != nil {
		slog.Warn("some game server addresses may be old", "err", err)
	}
}
