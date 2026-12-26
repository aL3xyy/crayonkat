package status

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/words"
)

// This file is the full details page of one monitor, at /m/{name}. It covers
// the last HistorySize checks, which are in memory. Everything older comes from
// the history file, see long.go.

// recentRows is how many of the newest checks the table lists.
const recentRows = 20

type detailPage struct {
	Nav      nav
	Local    bool // the viewer is at this machine with the dashboard on
	Row      row
	Address  string // empty when this viewer mustn't see it
	Min, Max string
	Span     string // "last 12 checks · 6 min"
	Recent   []recentCheck
	Long     longView
}

// recentCheck is one line of the recent checks table.
type recentCheck struct {
	Time, State, Word, Response, Took, What string
}

const (
	// Adding up a day of checks is the only expensive thing a visitor can ask
	// for. With a limit, a flood of visitors can't take the disk and the CPU
	// away from the checks.
	maxLongReads = 2
	// After this long the page comes without the history.
	longReadLimit = 3 * time.Second
)

// longReader reads the history for the details pages, a few at a time.
type longReader struct {
	db   *history.DB
	busy chan struct{} // Holds one value per running read.
}

func (l longReader) read(ctx context.Context, m MonitorStatus, now time.Time) (longView, error) {
	ctx, cancel := context.WithTimeout(ctx, longReadLimit)
	defer cancel()
	select {
	case l.busy <- struct{}{}:
		defer func() { <-l.busy }()
		return readLong(ctx, l.db, m, now)
	case <-ctx.Done():
		return longView{}, ctx.Err()
	}
}

// detailHandler serves /m/{name}. An unknown name is a 404.
func detailHandler(store *Store, opts Options, a *admin) http.HandlerFunc {
	long := longReader{opts.History, make(chan struct{}, maxLongReads)}
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		for _, m := range store.Snapshot() {
			if m.Name != name {
				continue
			}
			now := time.Now()
			p := buildDetail(m, now, opts, fromThisMachine(r))
			p.Nav = a.publicNav(w, r)
			if opts.History != nil {
				view, err := long.read(r.Context(), m, now)
				// Without it the page still has the recent checks. A
				// visitor who left isn't an error, and a flood shouldn't
				// fill the log.
				if err != nil && r.Context().Err() == nil && !errors.Is(err, context.DeadlineExceeded) {
					slog.Error("read history for the details page", "err", err)
				}
				view.Failed = err != nil
				p.Long = view
			}
			page, err := build("detail", p)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			if takesGzip(r) {
				page = compress(page)
			}
			sendTo(w, r, page)
			return
		}
		http.NotFound(w, r)
	}
}

// buildDetail builds the page. fromHere says whether the viewer is at this
// machine (see fromThisMachine); with the dashboard on, they may see the
// full address and an Edit link.
func buildDetail(m MonitorStatus, now time.Time, opts Options, fromHere bool) detailPage {
	admin := opts.Monitors != nil
	local := admin && fromHere
	p := detailPage{
		Local:   local,
		Row:     buildRow(m, now, opts.ShowLinks),
		Address: addressFor(m.Target, opts.ShowLinks, local),
		Recent:  recentChecks(m.Checks, kindOf(m.Target), now),
	}
	if lo, hi, ok := latencyRange(m.Checks); ok {
		p.Min, p.Max = fmtLatency(lo), fmtLatency(hi)
	}
	if n := len(m.Checks); n > 0 {
		p.Span = fmt.Sprintf("last %d checks · %s", n, words.Span(now.Sub(m.Checks[0].At)))
	}
	return p
}

// addressFor is the target as this viewer may see it: all of it at the
// machine itself, otherwise only what the link rule allows.
func addressFor(target string, showLinks, local bool) string {
	if local {
		return readable(target)
	}
	return linkOf(target, showLinks)
}

// latencyRange is the fastest and slowest answer. Like responseTime, it
// leaves out checks that got no answer, whose latency is only how long it
// took to give up.
func latencyRange(checks []Check) (lo, hi time.Duration, ok bool) {
	for _, c := range checks {
		if !answered(c) {
			continue
		}
		if !ok || c.Latency < lo {
			lo = c.Latency
		}
		hi = max(hi, c.Latency)
		ok = true
	}
	return lo, hi, ok
}

// recentChecks lists the newest recentRows checks, newest first. Took is
// shown for every check: here it reads as how long the check ran, which is
// true for a timeout too.
func recentChecks(checks []Check, kind string, now time.Time) []recentCheck {
	var out []recentCheck
	for i := len(checks) - 1; i >= 0 && len(out) < recentRows; i-- {
		c := checks[i]
		rc := recentCheck{
			Time:     words.Clock(c.At, now, "15:04:05"),
			State:    stateOf[c.Status],
			Word:     wordOf(c.Status, c.Reason),
			Response: responseText(kind, c),
			Took:     fmtLatency(c.Latency),
		}
		if c.Reason != "" {
			rc.What = reasonText(c)
		}
		out = append(out, rc)
	}
	return out
}
