package status

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/stats"
)

// page is everything the template needs, already worked out, so the template
// only has to place it.
type page struct {
	Summary string
	State   string // up, degraded, down or waiting: picks the summary's color
	Rows    []row
}

// row is one monitor on the page.
type row struct {
	Name    string
	State   string // CSS class: up, degraded, down, unknown or waiting
	Status  string
	Reason  string
	Latency string // empty unless the site answered
	Checked string
	Uptime  string
	Bar     []string // one CSS class per slot, oldest first, padded with "empty"
}

// stateOf maps a status to the CSS class the page colors it with.
var stateOf = map[probe.Status]string{
	probe.StatusUp:       "up",
	probe.StatusDegraded: "degraded",
	probe.StatusDown:     "down",
	probe.StatusUnknown:  "unknown",
}

// buildPage turns a snapshot into the page. now is passed in so tests don't
// depend on the clock.
func buildPage(snap []MonitorStatus, now time.Time) page {
	p := page{Rows: make([]row, 0, len(snap))}
	p.Summary, p.State = summary(snap)
	for _, m := range snap {
		p.Rows = append(p.Rows, buildRow(m, now))
	}
	return p
}

func buildRow(m MonitorStatus, now time.Time) row {
	r := row{Name: m.Name, Uptime: uptime(m.Checks), Bar: make([]string, historySize)}
	// Pad on the left, so the newest check is always at the right end.
	pad := historySize - len(m.Checks)
	for i := range pad {
		r.Bar[i] = "empty"
	}
	for i, c := range m.Checks {
		r.Bar[pad+i] = stateOf[c.Status]
	}

	if len(m.Checks) == 0 {
		r.State, r.Status = "waiting", "Waiting for first check"
		return r
	}
	last := m.Checks[len(m.Checks)-1]
	r.State, r.Status, r.Reason = stateOf[last.Status], string(last.Status), string(last.Reason)
	r.Checked = ago(now, last.At)
	// For DOWN or UNKNOWN the latency is only how long it took to give up,
	// which would read as the site's speed.
	if last.Status == probe.StatusUp || last.Status == probe.StatusDegraded {
		r.Latency = last.Latency.Round(time.Millisecond).String()
	}
	return r
}

// uptime is the share of checks where the site answered (UP or DEGRADED),
// leaving out UNKNOWN: a rate limit or a cancel says nothing about the site.
// With nothing to count it returns "–" rather than 0% or a division by zero.
func uptime(checks []Check) string {
	var answered, counted int
	for _, c := range checks {
		switch c.Status {
		case probe.StatusUp, probe.StatusDegraded:
			answered++
			counted++
		case probe.StatusDown:
			counted++
		}
	}
	if counted == 0 {
		return "–"
	}
	pct := 100 * float64(answered) / float64(counted)
	// Rounded down to one decimal, so one failure never shows as 100%.
	return strconv.FormatFloat(math.Floor(pct*10)/10, 'f', -1, 64) + "%"
}

// since returns when the current state started: the finish time of the
// oldest check in the newest run of one status. UNKNOWN checks are skipped,
// since they say nothing about the site. all is true when nothing different
// came before the run, so the real start may be older than the history kept.
// With no known check, start is the zero time.
func since(checks []Check) (start time.Time, all bool) {
	var current probe.Status
	found := false
	for i := len(checks) - 1; i >= 0; i-- {
		c := checks[i]
		if c.Status == probe.StatusUnknown {
			continue
		}
		if !found {
			current, found = c.Status, true
		} else if c.Status != current {
			return start, false
		}
		start = c.At
	}
	return start, found
}

// responseTime returns the average and p95 latency of the checks where the
// site answered (UP or DEGRADED). A DOWN or UNKNOWN check's latency is only
// how long it took to give up, so it would skew both. ok is false when no
// check answered.
func responseTime(checks []Check) (avg, p95 time.Duration, ok bool) {
	var answered []time.Duration
	var sum time.Duration
	for _, c := range checks {
		if c.Status == probe.StatusUp || c.Status == probe.StatusDegraded {
			answered = append(answered, c.Latency)
			sum += c.Latency
		}
	}
	if len(answered) == 0 {
		return 0, 0, false
	}
	return sum / time.Duration(len(answered)), stats.Percentile(answered, 95), true
}

// outage is one run of DOWN checks. The times are check finish times, so
// they're accurate to one interval.
type outage struct {
	Start  time.Time    // the first failing check
	End    time.Time    // the first check that answered again; zero while still down
	Reason probe.Reason // why the first failing check failed
}

// lastOutage finds the newest run of DOWN checks. UNKNOWN checks neither end
// an outage nor count as recovery, since they say nothing about the site.
func lastOutage(checks []Check) (outage, bool) {
	var o outage
	found := false
	for i := len(checks) - 1; i >= 0; i-- {
		c := checks[i]
		switch {
		case c.Status == probe.StatusUnknown:
			continue
		case c.Status == probe.StatusDown:
			o.Start, o.Reason, found = c.At, c.Reason, true
		case found:
			// An answer before the run: the outage started after it.
			return o, true
		default:
			// Walking back, so this ends up as the first answer after the outage.
			o.End = c.At
		}
	}
	if !found {
		return outage{}, false
	}
	return o, true
}

// daysLeft is how many whole days remain until expiry, negative once it has
// passed. Rounded down, so a certificate that ran out an hour ago is -1, not 0.
func daysLeft(expiry, now time.Time) int {
	return int(math.Floor(expiry.Sub(now).Hours() / 24))
}

// summary describes the whole page from each monitor's latest check. DOWN
// wins over DEGRADED. Monitors still waiting, or whose latest check is
// UNKNOWN, don't count either way. If no monitor has a known result, the page
// says so instead of claiming everything is up.
func summary(snap []MonitorStatus) (text, state string) {
	var checked, known, down, degraded int
	for _, m := range snap {
		if len(m.Checks) == 0 {
			continue
		}
		checked++
		switch m.Checks[len(m.Checks)-1].Status {
		case probe.StatusUp:
			known++
		case probe.StatusDown:
			known++
			down++
		case probe.StatusDegraded:
			known++
			degraded++
		}
	}
	switch {
	case checked == 0:
		return "Waiting for the first checks", "waiting"
	case known == 0:
		return "Status unknown", "waiting"
	case down > 0:
		return fmt.Sprintf("%d down", down), "down"
	case degraded > 0:
		return fmt.Sprintf("%d degraded", degraded), "degraded"
	default:
		return "All systems up", "up"
	}
}

// ago says how long before now a check finished, in the largest whole unit.
func ago(now, at time.Time) string {
	d := now.Sub(at)
	switch {
	case d < time.Second:
		// Also covers an "at" slightly in the future after a clock change.
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	default:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	}
}
