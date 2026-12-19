package status

import (
	"context"
	"fmt"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/words"
)

// This file is the part of the details page that comes from the history file:
// uptime over days, outages and the 24-hour chart.

// maxOutages is how many outages the page lists.
const maxOutages = 20

const day = 24 * time.Hour

// longView is empty for a monitor without history.
type longView struct {
	Failed    bool // the file couldn't be read
	Uptimes   []uptimeCell
	Outages   []outageRow
	More      bool // there are older outages than these
	Chart     chart
	HasChart  bool
	ChartStep string // how much time one point covers, "10 min"
}

type uptimeCell struct {
	Span    string // "30 days"
	Percent string
	Note    string // how much it's based on
}

type outageRow struct {
	Started, Lasted, Reason string
	Open                    bool // still down
}

func readLong(ctx context.Context, db *history.DB, ms MonitorStatus, now time.Time) (longView, error) {
	m := scheduler.Monitor{Name: ms.Name, Target: ms.Target, Interval: ms.Interval}
	spans := []time.Duration{day, 7 * day, 30 * day}
	ups, first, err := db.Uptimes(ctx, m, now, spans...)
	if err != nil || first.IsZero() {
		return longView{}, err
	}
	outages, err := db.Outages(ctx, m, maxOutages+1)
	if err != nil {
		return longView{}, err
	}
	var v longView
	for i, u := range ups {
		v.Uptimes = append(v.Uptimes, uptimeOver(spans[i], u, first, now))
	}
	if len(outages) > maxOutages {
		outages, v.More = outages[:maxOutages], true
	}
	for _, o := range outages {
		v.Outages = append(v.Outages, outageLine(o, now))
	}

	start, size, n := dayGroups(m.Interval, now)
	if n == 0 {
		return v, nil
	}
	groups, err := db.Groups(ctx, m, start, size, n)
	if err != nil {
		return longView{}, err
	}
	slots := make([]slot, n)
	for i, g := range groups {
		slots[i] = slot{answered: g.Answered > 0, down: g.Down > 0, latency: g.Latency}
	}
	v.Chart, v.HasChart = drawChart(slots)
	v.ChartStep = every(size)
	return v, nil
}

// uptimeOver is the uptime of one span. A site that wasn't watched the whole
// time says since when, so three good days don't look like a good month.
func uptimeOver(span time.Duration, u history.Uptime, first, now time.Time) uptimeCell {
	c := uptimeCell{Span: fmt.Sprintf("%d days", span/day), Percent: "–"}
	if span == day {
		c.Span = "24 hours"
	}
	total := u.Up + u.Down
	switch {
	case total == 0:
		c.Note = "no checks"
		return c
	case first.After(now.Add(-span)):
		c.Note = "since " + words.Clock(first, now, "15:04")
	default:
		c.Note = fmt.Sprintf("%d of %d checks failed", u.Down, total)
	}
	// Two decimals, because 99.95% and 99.9% are very different months.
	c.Percent = percent(u.Up, total, 2)
	return c
}

func outageLine(o history.Outage, now time.Time) outageRow {
	r := outageRow{Started: words.Clock(o.Start, now, "15:04"), Reason: words.Reason(o.Reason)}
	switch {
	case o.End.IsZero():
		r.Open = true
		r.Lasted = words.Span(now.Sub(o.Start)) + ", not over yet"
	case o.Removed:
		r.Lasted = words.Span(o.End.Sub(o.Start)) + ", then the site was removed"
	default:
		r.Lasted = words.Span(o.End.Sub(o.Start))
	}
	return r
}

// dayGroups splits the last 24 hours into the groups of the chart: 10 minutes
// each, or two intervals if that's longer, so a group is never empty just
// because no check was due. The last group is the one that's filling up now.
// With checks every few hours too few points are left for a chart, so n is 0.
func dayGroups(interval time.Duration, now time.Time) (start time.Time, size time.Duration, n int) {
	size = max(10*time.Minute, 2*interval)
	if n = int((day + size - 1) / size); n < 6 {
		return time.Time{}, 0, 0
	}
	return now.Truncate(size).Add(-time.Duration(n-1) * size), size, n
}
