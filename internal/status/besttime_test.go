package status

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/history"
)

// india is half an hour off from full hours in UTC.
var india = time.FixedZone("IST", 5*3600+1800)

// partsAt makes an hour of pings at an hour of the day, on each of the last days.
func partsAt(now time.Time, hour, days int, change func(day int, p *history.NetPart)) []history.NetPart {
	var out []history.NetPart
	for d := range days {
		for q := range 4 {
			p := history.NetPart{Start: time.Date(now.Year(), now.Month(), now.Day()-1-d, hour, 15*q, 0, 0, now.Location()).UTC(),
				Sent: 900, Average: 40 * time.Millisecond, Best: 38 * time.Millisecond, Worst: 45 * time.Millisecond}
			if q == 3 && change != nil {
				change(d, &p)
			}
			out = append(out, p)
		}
	}
	return out
}

func TestBestTimes(t *testing.T) {
	now := time.Date(2026, 12, 22, 14, 0, 0, 0, india)
	ms := time.Millisecond
	spikes := func(on int) func(int, *history.NetPart) {
		return func(d int, p *history.NetPart) {
			if d < on {
				p.Worst = 200 * ms
			}
		}
	}
	slower := func(by time.Duration) func(int, *history.NetPart) {
		return func(_ int, p *history.NetPart) { p.Average += by }
	}
	all := func(lists ...[]history.NetPart) (out []history.NetPart) {
		for _, l := range lists {
			out = append(out, l...)
		}
		return out
	}
	evening := partsAt(now, 20, 10, nil)
	for i := range evening {
		evening[i].Average += 20 * ms
	}
	// steady is 10 days with the same ping, some with a spike.
	steady := func(hour, ping, bad int) []history.NetPart {
		list := partsAt(now, hour, 10, spikes(bad))
		for i := range list {
			list[i].Average = time.Duration(ping) * ms
		}
		return list
	}
	silent := func(hour int) []history.NetPart {
		list := partsAt(now, hour, 10, nil)
		for i := range list {
			p := &list[i]
			p.Lost, p.Average, p.Best, p.Worst = p.Sent, 0, 0, 0
		}
		return list
	}
	dead, deadMorning := silent(20), silent(9)
	for _, tt := range []struct {
		name       string
		parts      []history.NetPart
		lead, note string
	}{
		{"nothing", nil, "Not enough data yet", "5 days"},
		{"one time only", partsAt(now, 20, 20, nil), "Not enough data yet", ""},
		{"too few days", all(partsAt(now, 20, 20, nil), partsAt(now, 9, 4, nil)), "Not enough data yet", ""},
		{"all the same", all(partsAt(now, 20, 20, nil), partsAt(now, 9, 20, slower(ms))), "Any time is good", "about 40 ms"},
		{"slow evenings", all(evening, partsAt(now, 9, 10, nil)), "8 AM to 12 PM", "Usually 40 ms, with problems on 0 of 10 days. The worst time is 8 PM to 12 AM: usually 60 ms"},
		// Same ping. 4 of 20 days is better than 3 of 6.
		{"share, not number", all(partsAt(now, 20, 20, spikes(4)), partsAt(now, 9, 6, spikes(3))), "8 PM to 12 AM", "problems on 4 of 20 days. The worst time is 8 AM to 12 PM: usually 40 ms, with problems on 3 of 6 days"},
		// 1 bad day more in 20 is chance.
		{"about the same", all(partsAt(now, 1, 20, nil), partsAt(now, 13, 20, spikes(1)), partsAt(now, 20, 20, spikes(15))), "12 PM to 4 PM", "The worst time is 8 PM"},
		// Each one is within 2 ms of the next, but not of the last.
		{"small steps", all(steady(9, 44, 0), steady(13, 42, 2), steady(20, 40, 4)), "12 PM to 4 PM", "The worst time is 8 AM to 12 PM: usually 44 ms"},
		{"small steps, no trouble", all(steady(9, 44, 0), steady(13, 42, 0), steady(20, 40, 0)), "8 PM to 12 AM", "The worst time is 8 AM to 12 PM: usually 44 ms"},
		{"never an answer in the evening", all(steady(9, 40, 0), steady(13, 40, 0), dead), "12 PM to 4 PM", "The worst time is 8 PM to 12 AM: no answers at all"},
		{"one time answers", all(steady(9, 40, 0), dead), "8 AM to 12 PM", "no answers at all"},
		{"never an answer", all(dead, deadMorning), "No answers", "nothing to compare"},
		{"answers on a few evenings", all(silent(13), deadMorning, partsAt(now, 20, 3, nil)), "No answers", "nothing to compare"},
		{"always bad", all(steady(9, 40, 10), steady(20, 40, 10)), "All times are similar", "at least half"},
		// All else the same, the later one.
		{"tie", all(partsAt(now, 1, 10, nil), partsAt(now, 20, 10, nil), partsAt(now, 9, 10, spikes(9))), "8 PM to 12 AM", "The worst time is 8 AM"},
	} {
		got := bestTimes(tt.parts, now)
		if got.Lead != tt.lead || !strings.Contains(got.Note, tt.note) {
			t.Errorf("%s: %q, %q", tt.name, got.Lead, got.Note)
		}
	}

	// 11:45 PM in India is another day in UTC, and still the evening.
	got := bestTimes(partsAt(now, 23, 6, func(d int, p *history.NetPart) {
		switch d {
		case 0:
			p.Best, p.Worst = 21*ms, 300*ms
		case 1:
			p.Lost = 900 // Nobody answered: a bad day, but no record.
			p.Average, p.Best, p.Worst = 0, 0, 0
		}
	}), now)
	if p := got.Parts[5]; p.Days != 6 || p.Bad != 2 || p.From != "8 PM" || p.Height() != 33 {
		t.Errorf("evening = %+v", p)
	}
	if got.Low.Ping != "21 ms" || got.Low.When != "Dec 21, 11 PM" || got.High.Ping != "300 ms" {
		t.Errorf("records = %+v, %+v", got.Low, got.High)
	}
	if d := got.Days; len(d) != 7 || d[0] != (dayRow{Day: "Tue", Low: "–", High: "–"}) || d[1] != (dayRow{"Mon", "21 ms", "11 PM", "300 ms", "11 PM"}) {
		t.Errorf("days = %+v", d)
	}
	// A quarter of an hour is no evening.
	if p := bestTimes(partsAt(now, 20, 1, nil)[:1], now).Parts[5]; p.Days != 0 {
		t.Errorf("15 minutes count as a day: %+v", p)
	}
}

func TestBestTimeOnPage(t *testing.T) {
	db, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := db.StartWriter(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	pings := make([]connection.Ping, connection.PerMinute)
	for i := range pings {
		pings[i] = 400
	}
	for i := range 40 {
		w.NetMinute(connection.Minute{Start: time.Now().Truncate(time.Minute).Add(-time.Duration(i+2) * time.Minute).Unix(), Pings: map[string][]connection.Ping{"cs2-bom2": pings}})
	}
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	m, _, _ := newTestMonitors(t)
	b := box(connection.Good, 40, 0)
	b.Server.ID, b.Server.Game, b.Server.City, b.Picked = "cs2-bom2", "CS2", "Mumbai", true
	c := &fakeConnection{status: connection.Status{On: true, Servers: []connection.Box{b}, Game: b}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}, History: db})
	rec := do(h, "GET", "/admin/connection/best", nil)
	if body := rec.Body.String(); rec.Code != 200 || !strings.Contains(body, "CS2 Mumbai") || !strings.Contains(body, "Not enough data yet") || !strings.Contains(body, `40<span class="unit"> ms`) {
		t.Errorf("code %d: %s", rec.Code, body)
	}
	c.status.On = false
	if code := do(h, "GET", "/admin/connection/best", nil).Code; code != 404 {
		t.Errorf("stopped: %d", code)
	}
}
