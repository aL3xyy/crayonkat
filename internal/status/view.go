package status

import (
	"fmt"
	"html/template"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/outage"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/stats"
	"github.com/aL3xyy/crayonkat/internal/words"
)

// page is everything the template needs, already worked out, so the template
// only has to place it.
type page struct {
	Nav      nav
	Headline headline
	Cat      template.HTML // the cat SVG for the overall state
	Updated  string        // clock time of this render
	Rows     []row
}

// headline is the big line at the top, split so the status word can take
// its colour: Lead + Word + Tail, like "shop is " + "down".
type headline struct {
	Lead, Word, Tail string
	State            string // up, degraded, down, unknown, waiting or empty
	Note             string // the smaller line under it, if any
}

// Text is the headline as plain text, for the browser tab.
func (h headline) Text() string { return h.Lead + h.Word + h.Tail }

// moodOf picks the cat for the overall state. Only an all-good page gets
// the playful routine; anything off keeps the cat still.
var moodOf = map[string]string{
	"up":       "draw",
	"down":     "alarm",
	"degraded": "idle",
	"unknown":  "idle",
	"waiting":  "sleep",
	"empty":    "invite",
}

// row is one monitor: the line that's always visible, and the details
// that open under it.
type row struct {
	Name    string
	Picture string        // file name, or empty
	Logo    template.HTML // of the game, only for game servers
	Kind    string        // HTTPS, HTTP, TCP, DNS, TLS or what kindOf says for a game server
	State   string        // CSS class: up, degraded, down, unknown or waiting
	Word    string        // the status as a word for people
	Bars    []bar         // HistorySize of them, oldest first, padded with "empty"
	Uptime  string
	Latency string // "–" unless the latest check got an answer

	// Details. Empty strings are left out by the template.
	What         string // what went wrong, when the latest check wasn't UP
	Since        string // how long the current state has lasted; empty for UNKNOWN
	Response     string
	ResponseTime string // average
	ResponseP95  string
	Cert         cert
	HasCert      bool
	LastOutage   string
	Every        string // check interval, like "30 s"
	Checked      string // how long ago the latest check finished; empty before the first one
	Link         string // only with -show-links, and only for http(s)
	Chart        chart
	HasChart     bool
}

// bar is one slot of the history bar, with its tooltip.
type bar struct {
	State string
	Title string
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
func buildPage(snap []MonitorStatus, now time.Time, showLinks bool) page {
	h := summary(snap, now)
	p := page{Headline: h, Cat: cats[moodOf[h.State]], Updated: now.Format("15:04:05"), Rows: make([]row, 0, len(snap))}
	for _, m := range snap {
		p.Rows = append(p.Rows, buildRow(m, now, showLinks))
	}
	return p
}

func buildRow(m MonitorStatus, now time.Time, showLinks bool) row {
	r := row{
		Name:    m.Name,
		Picture: m.Picture,
		Logo:    logoFor(m.Target),
		Kind:    kindOf(m.Target),
		Bars:    bars(m.Checks, now),
		Uptime:  uptime(m.Checks),
		Latency: "–",
		Every:   every(m.Interval),
		Link:    linkOf(m.Target, showLinks),
	}
	if len(m.Checks) == 0 {
		r.State, r.Word = "waiting", "Waiting"
		return r
	}

	last, live := m.current(now)
	r.Checked = ago(now, last.At)
	r.LastOutage = outageText(m.Checks, now, live)
	r.Cert, r.HasCert = certLine(m.Checks, now)
	r.Chart, r.HasChart = buildChart(m.Checks)
	if avg, p95, ok := responseTime(m.Checks); ok {
		r.ResponseTime, r.ResponseP95 = fmtLatency(avg), fmtLatency(p95)
	}

	if !live {
		r.State, r.Word, r.Response = "waiting", "Waiting", "–"
		r.What = "No recent check, so its state isn't known yet."
		return r
	}
	r.State, r.Word = stateOf[last.Status], wordOf(last.Status, last.Reason)
	r.Response = responseText(r.Kind, last)
	switch last.Status {
	case probe.StatusUp:
		r.Latency = fmtLatency(last.Latency)
		r.Since = sinceText(m.Checks, now)
	case probe.StatusDegraded:
		r.Latency = fmtLatency(last.Latency)
		r.What, r.Since = reasonText(last), sinceText(m.Checks, now)
	case probe.StatusDown:
		// The latency of a DOWN check is only how long it took to give up,
		// so the column stays "–" instead of showing it as the site's speed.
		r.What, r.Since = reasonText(last), sinceText(m.Checks, now)
	default:
		// UNKNOWN isn't a state of the site, so there's no "since".
		r.What = reasonText(last)
	}
	return r
}

// bars lays the checks out in HistorySize slots, padded on the left so the
// newest check is always at the right end.
func bars(checks []Check, now time.Time) []bar {
	out := make([]bar, HistorySize)
	pad := HistorySize - len(checks)
	for i := range pad {
		out[i] = bar{"empty", "No data"}
	}
	for i, c := range checks {
		out[pad+i] = bar{stateOf[c.Status], words.Clock(c.At, now, "15:04:05") + " · " + wordOf(c.Status, c.Reason)}
	}
	return out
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
	return percent(answered, counted, 1)
}

// percent shows part of total, rounded down, so one failure never shows as
// 100%.
func percent(part, total, decimals int) string {
	scale := math.Pow10(decimals)
	return strconv.FormatFloat(math.Floor(100*scale*float64(part)/float64(total))/scale, 'f', -1, 64) + "%"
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
	var latencies []time.Duration
	var sum time.Duration
	for _, c := range checks {
		if answered(c) {
			latencies = append(latencies, c.Latency)
			sum += c.Latency
		}
	}
	if len(latencies) == 0 {
		return 0, 0, false
	}
	return sum / time.Duration(len(latencies)), stats.Percentile(latencies, 95), true
}

// downtime is one outage. The times are check finish times, so they're
// accurate to one interval.
type downtime struct {
	Start  time.Time    // the first failing check
	End    time.Time    // the first check that answered again; zero while still down
	Reason probe.Reason // why the first failing check failed
}

// lastOutage finds the newest outage, by the same rules as the outage list.
func lastOutage(checks []Check) (last downtime, found bool) {
	var site outage.State
	for _, c := range checks {
		next, ev := site.Next(c.Status, c.Reason, c.At)
		switch ev {
		case outage.Started:
			last, found = downtime{Start: next.Since, Reason: next.Reason}, true
		case outage.Ended:
			last.End = c.At
		}
		site = next
	}
	return last, found
}

// daysLeft is how many whole days remain until expiry, negative once it has
// passed. Rounded down, so a certificate that ran out an hour ago is -1, not 0.
func daysLeft(expiry, now time.Time) int {
	return int(math.Floor(expiry.Sub(now).Hours() / 24))
}

// summary writes the headline from each monitor's current check. DOWN wins
// over DEGRADED. Monitors still waiting, or whose latest check is UNKNOWN,
// don't count either way, but they stop the page from saying "All up". If no
// monitor has a known result, the page says so instead of guessing.
func summary(snap []MonitorStatus, now time.Time) headline {
	var checked, up, down, degraded int
	var downName, degradedName string
	for _, m := range snap {
		last, live := m.current(now)
		if !live {
			continue
		}
		checked++
		switch last.Status {
		case probe.StatusUp:
			up++
		case probe.StatusDown:
			down++
			downName = m.Name
		case probe.StatusDegraded:
			degraded++
			degradedName = m.Name
		}
	}
	total := len(snap)
	fine := fmt.Sprintf("%d of %d monitors fine", up, total)
	switch {
	case total == 0:
		return headline{Lead: "Nothing to watch yet", State: "empty", Note: "Add a website, port or domain to start"}
	case checked == 0:
		return headline{Word: "Waiting", Tail: " for the first checks", State: "waiting", Note: "Results show up after the first round of checks"}
	case up+down+degraded == 0:
		return headline{Lead: "Status ", Word: "unknown", State: "unknown", Note: "The latest checks couldn't tell either way"}
	case down > 0:
		return headline{Lead: count(down, downName), Word: "down", State: "down", Note: fine}
	case degraded > 0:
		return headline{Lead: count(degraded, degradedName), Word: "degraded", State: "degraded", Note: fine}
	case up < total:
		return headline{Lead: fmt.Sprintf("%d of %d monitors ", up, total), Word: "up", State: "up", Note: "The rest have no result yet"}
	case total == 1:
		return headline{Lead: snap[0].Name + " is ", Word: "up", State: "up"}
	default:
		return headline{Lead: fmt.Sprintf("All %d monitors ", total), Word: "up", State: "up"}
	}
}

// count names the monitor when there's only one, so the headline answers
// "what's broken?" without opening anything.
func count(n int, name string) string {
	if n == 1 {
		return name + " is "
	}
	return fmt.Sprintf("%d monitors ", n)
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
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
	}
}

// units wraps what follows the number in a text like "140 ms" or "99.9%", so
// the page can make it smaller. Other text stays as it is.
func units(s string) template.HTML {
	end := strings.LastIndexAny(s, "0123456789") + 1
	number, unit := template.HTMLEscapeString(s[:end]), template.HTMLEscapeString(s[end:])
	if number == "" || unit == "" {
		return template.HTML(number + unit)
	}
	return template.HTML(number + `<span class="unit">` + unit + `</span>`)
}
