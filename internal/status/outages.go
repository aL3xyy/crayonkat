package status

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

// This file is the log of internet outages on the Connection page.

const (
	// outageYear is how far back it goes.
	outageYear = 365 * 24 * time.Hour
	// outageRows is how many a month shows. More than that, and only the sum
	// matters.
	outageRows = 50
	// The page asks every second, but new ones are only saved every few.
	outagesFor = 4 * time.Second
)

// outageLog keeps the last read for a moment.
type outageLog struct {
	mu   sync.Mutex
	read time.Time
	list []connection.Outage
}

// outageMonth is a month with outages. One that goes into the next month
// counts where it started.
type outageMonth struct {
	Name string
	Sum  string // "3 outages, 12 min"
	Rows []netOutageRow
	More int // Left out of Rows.
}

type netOutageRow struct {
	ID     string
	When   string
	Length string
	Cause  string
	Going  bool
}

// measuring is false after Stop. The end of an outage may not be saved yet
// then, but nobody watches it anymore.
func (a *admin) outageMonths(ctx context.Context, measuring bool) []outageMonth {
	if a.history == nil {
		return nil
	}
	now := time.Now()
	l := &a.outages
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.read).Abs() >= outagesFor {
		list, err := a.history.NetOutages(ctx, now.Add(-outageYear))
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("read the outage log", "err", err)
			}
		} else {
			l.list = list
		}
		l.read = now // After a failure too, or the log gets a line every second.
	}
	list := l.list
	if !measuring {
		list = slices.Clone(list)
		for i := range list {
			if list[i].State == connection.Going {
				list[i].State = connection.Unseen
			}
		}
	}
	return monthsOf(list, now)
}

// monthsOf sorts outages, newest first, into months of now's time zone.
func monthsOf(list []connection.Outage, now time.Time) []outageMonth {
	var months []outageMonth
	var count int
	var total time.Duration
	for _, o := range list {
		start := o.Start.In(now.Location())
		if name := start.Format("January 2006"); len(months) == 0 || months[len(months)-1].Name != name {
			months = append(months, outageMonth{Name: name, Sum: "None that count"})
			count, total = 0, 0
		}
		m := &months[len(months)-1]
		took := o.End.Sub(o.Start)
		if o.State == connection.Going {
			took = max(now.Sub(o.Start), 0)
		}
		// A cable someone pulled out is no internet outage, and the sum is what
		// people show their provider.
		if o.Cause != connection.NoConnection {
			count, total = count+1, total+took
			m.Sum = "1 outage, " + length(total)
			if count > 1 {
				m.Sum = fmt.Sprintf("%d outages, %s", count, length(total))
			}
		}
		if len(m.Rows) == outageRows {
			m.More++
			continue
		}
		row := netOutageRow{ID: fmt.Sprint("out-", o.Start.Unix()), When: outageTime(start, now), Length: length(took), Cause: outageCause[o.Cause], Going: o.State == connection.Going}
		if o.State == connection.Unseen {
			row.Length = "at least " + row.Length
		}
		m.Rows = append(m.Rows, row)
	}
	return months
}

// outageCause says where it looked to be. The router answers, so it's behind
// that: a guess, and a good one.
var outageCause = map[connection.Cause]string{
	connection.Provider:       "Your provider",
	connection.Home:           "Your router or WiFi",
	connection.HomeOrProvider: "Your router or provider",
	connection.NoConnection:   "This PC wasn't connected (not counted)",
}

func outageTime(t, now time.Time) string {
	clock := t.Format("3:04 PM")
	switch t.Format(time.DateOnly) {
	case now.Format(time.DateOnly):
		return "Today, " + clock
	case now.AddDate(0, 0, -1).Format(time.DateOnly):
		return "Yesterday, " + clock
	}
	return t.Format("Mon, Jan 2, ") + clock
}

// length is how long something took, in the two biggest units.
func length(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	two := func(a int, unitA string, b int, unitB string) string {
		if b == 0 {
			return fmt.Sprintf("%d %s", a, unitA)
		}
		return fmt.Sprintf("%d %s %d %s", a, unitA, b, unitB)
	}
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 60*60:
		return two(s/60, "min", s%60, "s")
	case s < 24*60*60:
		return two(s/3600, "h", s%3600/60, "min")
	}
	return two(s/86400, "d", s%86400/3600, "h")
}

// OutageSet changes when an outage starts or ends. Then the page puts in the
// whole list again. How long one is going on isn't part of it.
func (p connectionPage) OutageSet() string {
	var b strings.Builder
	for _, m := range p.Outages {
		fmt.Fprint(&b, m.Name, m.More)
		for _, r := range m.Rows {
			b.WriteString(r.ID + r.When)
			if !r.Going {
				b.WriteString(r.Length)
			}
		}
	}
	return b.String()
}
