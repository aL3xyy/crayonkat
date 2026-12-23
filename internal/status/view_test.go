package status

import (
	"html/template"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// checks builds a history from statuses, oldest first.
func checks(statuses ...probe.Status) []Check {
	var cs []Check
	for _, s := range statuses {
		cs = append(cs, Check{Status: s})
	}
	return cs
}

const (
	up       = probe.StatusUp
	degraded = probe.StatusDegraded
	down     = probe.StatusDown
	unknown  = probe.StatusUnknown
)

func TestUptime(t *testing.T) {
	tests := []struct {
		name   string
		checks []Check
		want   string
	}{
		{"no checks yet", nil, "–"},
		{"all up", checks(up, up, up), "100%"},
		{"one of four down", checks(up, down, up, up), "75%"},
		// The site answered, just slowly: that's up.
		{"degraded counts as up", checks(up, degraded), "100%"},
		// Rate limits and cancels say nothing about the site, so they're left out.
		{"unknown is left out", checks(up, unknown, down, unknown), "50%"},
		{"only unknown", checks(unknown, unknown), "–"},
		// Rounded down, so a single failure never shows as 100%.
		{"59 checks all up", checks(slices.Repeat([]probe.Status{up}, 59)...), "100%"},
		{"59 of 60 up", append(checks(slices.Repeat([]probe.Status{up}, 59)...), Check{Status: down}), "98.3%"},
		{"999 of 1000 never shows 100", append(checks(slices.Repeat([]probe.Status{up}, 999)...), Check{Status: down}), "99.9%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := uptime(tt.checks); got != tt.want {
				t.Errorf("uptime() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHeadline(t *testing.T) {
	mon := func(name string, statuses ...probe.Status) MonitorStatus {
		return MonitorStatus{Name: name, Interval: 30 * time.Second, Checks: timed(statuses...)}
	}
	now := sinceBase.Add(time.Minute)
	old := func(m MonitorStatus) MonitorStatus {
		for i := range m.Checks {
			m.Checks[i].At = m.Checks[i].At.Add(-time.Hour)
		}
		return m
	}
	tests := []struct {
		name string
		snap []MonitorStatus
		want headline
	}{
		{"no monitors", nil, headline{Lead: "Nothing to watch yet", State: "empty", Note: "Add a website, port or domain to start"}},
		{"nothing checked yet", []MonitorStatus{mon("a"), mon("b")},
			headline{Word: "Waiting", Tail: " for the first checks", State: "waiting", Note: "Results show up after the first round of checks"}},
		// Only the latest check counts: a past failure is history, not now.
		{"all up", []MonitorStatus{mon("a", up), mon("b", down, up)}, headline{Lead: "All 2 monitors ", Word: "up", State: "up"}},
		{"the only one up", []MonitorStatus{mon("blog", up)}, headline{Lead: "blog is ", Word: "up", State: "up"}},
		// One down gets named, so the headline answers "what's broken?".
		{"one down", []MonitorStatus{mon("blog", up), mon("shop", up, down)},
			headline{Lead: "shop is ", Word: "down", State: "down", Note: "1 of 2 monitors are up"}},
		{"two down beats degraded", []MonitorStatus{mon("a", down), mon("b", down), mon("c", degraded), mon("d", up)},
			headline{Lead: "2 monitors ", Word: "down", State: "down", Note: "1 of 4 monitors are up"}},
		{"one degraded", []MonitorStatus{mon("blog", up), mon("jellyfin", degraded)},
			headline{Lead: "jellyfin is ", Word: "having problems", State: "degraded", Note: "1 of 2 monitors are up"}},
		// Waiting and UNKNOWN don't make the page look broken, but "All up"
		// would claim more than is known.
		{"some not known yet", []MonitorStatus{mon("a", up), mon("b"), mon("c", unknown)},
			headline{Lead: "1 of 3 monitors ", Word: "up", State: "up", Note: "The rest have no result yet"}},
		// After a restart the old checks are back, but they say nothing about
		// now, good or bad.
		{"only old checks", []MonitorStatus{old(mon("a", up)), old(mon("b", down))},
			headline{Word: "Waiting", Tail: " for the first checks", State: "waiting", Note: "Results show up after the first round of checks"}},
		{"one old check", []MonitorStatus{mon("a", up), old(mon("b", down))},
			headline{Lead: "1 of 2 monitors ", Word: "up", State: "up", Note: "The rest have no result yet"}},
		// Every latest result UNKNOWN: no evidence either way.
		{"only unknown", []MonitorStatus{mon("a", up, unknown), mon("b")},
			headline{Lead: "Status ", Word: "unknown", State: "unknown", Note: "The latest checks couldn't tell if your monitors are up"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := summary(tt.snap, now); got != tt.want {
				t.Errorf("summary() = %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestAgo(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		at   time.Time
		want string
	}{
		{now, "just now"},
		{now.Add(-999 * time.Millisecond), "just now"},
		{now.Add(-12 * time.Second), "12s ago"},
		{now.Add(-59 * time.Second), "59s ago"},
		{now.Add(-time.Minute), "1m ago"},
		{now.Add(-90 * time.Minute), "1h ago"},
		{now.Add(-47 * time.Hour), "47h ago"},
		{now.Add(-71 * time.Hour), "2d ago"},
		// The page renders a moment after the store, so "at" can be a hair
		// in the future on a clock adjustment. Never show a negative age.
		{now.Add(time.Second), "just now"},
	}
	for _, tt := range tests {
		if got := ago(now, tt.at); got != tt.want {
			t.Errorf("ago(%s before now) = %q, want %q", now.Sub(tt.at), got, tt.want)
		}
	}
}

func TestBuildRow(t *testing.T) {
	now := sinceBase.Add(2 * time.Minute)
	mon := func(c Check) MonitorStatus {
		c.At = sinceBase
		return MonitorStatus{Name: "api", Target: "https://api.example", Interval: time.Minute, Checks: []Check{c}}
	}
	tests := []struct {
		name                    string
		mon                     MonitorStatus
		wantState, wantWord     string
		wantLatency, wantWhat   string
		wantSince, wantResponse string
	}{
		{"waiting", MonitorStatus{Name: "api", Target: "https://api.example"}, "waiting", "Waiting", "–", "", "", ""},
		// "Up for over 2 min" heads the details page.
		{"up", mon(Check{Status: up, StatusCode: 200, Latency: 212 * time.Millisecond}), "up", "Up", "212 ms", "", "for over 2 min", "200 OK"},
		{"slow", mon(Check{Status: degraded, Reason: probe.ReasonSlow, StatusCode: 200, Latency: 10400 * time.Millisecond}),
			"degraded", "Slow", "10.4 s", "Answered, but took 10.4 s.", "for over 2 min", "200 OK"},
		// For DOWN and UNKNOWN the latency is only how long it took to give
		// up, so it's not shown as if it were the site's speed.
		{"down", mon(Check{Status: down, Reason: probe.ReasonTimeout, Latency: 15 * time.Second}),
			"down", "Down", "–", "There was no answer in time.", "for over 2 min", "No response"},
		// UNKNOWN has no "since": it isn't a state of the site.
		{"unknown", mon(Check{Status: unknown, Reason: probe.ReasonRateLimited, StatusCode: 429}),
			"unknown", "Unknown", "–", "The website is limiting requests (429), so this check can't tell if it's up.", "", "429 Too Many Requests"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := buildRow(tt.mon, now, false)
			got := []string{r.State, r.Word, r.Latency, r.What, r.Since, r.Response}
			want := []string{tt.wantState, tt.wantWord, tt.wantLatency, tt.wantWhat, tt.wantSince, tt.wantResponse}
			if !slices.Equal(got, want) {
				t.Errorf("state, word, latency, what, since, response =\n%q\nwant\n%q", got, want)
			}
		})
	}
}

// After CrayonKat was off, the row keeps its history but doesn't pass the old
// state off as the current one.
func TestBuildRowOldChecks(t *testing.T) {
	m := MonitorStatus{Name: "api", Target: "https://api.example", Interval: 30 * time.Second, Checks: timed(up, down, down)}
	m.Checks[0].Latency = 200 * time.Millisecond
	r := buildRow(m, sinceBase.Add(24*time.Hour), false)
	got := []string{r.State, r.Word, r.Latency, r.What, r.Since, r.Response, r.Checked, r.Uptime, r.ResponseTime, r.LastOutage, r.Bars[HistorySize-1].Title}
	want := []string{"waiting", "Waiting", "–", "There's no recent check, so the status isn't known yet.", "", "–",
		"23h ago", "33.3%", "200 ms", "18 Dec 14:00:30, still down at the last check", "18 Dec 14:01:00 · Down"}
	if !slices.Equal(got, want) {
		t.Errorf("row =\n%q\nwant\n%q", got, want)
	}
}

func TestCurrent(t *testing.T) {
	m := MonitorStatus{Interval: 30 * time.Second, Checks: timed(down, up)}
	newest := m.Checks[1]
	if c, ok := m.current(newest.At.Add(time.Minute)); !ok || c != newest {
		t.Errorf("a minute later = %+v, %v; want the newest check", c, ok)
	}
	if _, ok := m.current(newest.At.Add(time.Hour)); ok {
		t.Error("an hour later it's still current")
	}
	if _, ok := (MonitorStatus{Interval: time.Minute}).current(sinceBase); ok {
		t.Error("a monitor without checks has a current one")
	}
}

func TestBuildRowBars(t *testing.T) {
	m := MonitorStatus{Checks: timed(up, down)}
	bars := buildRow(m, sinceBase, false).Bars
	if len(bars) != HistorySize {
		t.Fatalf("bars = %d, want %d", len(bars), HistorySize)
	}
	// Padded on the left, newest on the right, each with a tooltip.
	want := []bar{{"empty", "No data"}, {"up", "14:00:00 · Up"}, {"down", "14:00:30 · Down"}}
	if got := []bar{bars[0], bars[HistorySize-2], bars[HistorySize-1]}; !slices.Equal(got, want) {
		t.Errorf("bars = %v, want %v", got, want)
	}
}

// timed builds a history like checks, with check i finishing at base + i*30s.
func timed(statuses ...probe.Status) []Check {
	cs := checks(statuses...)
	for i := range cs {
		cs[i].At = sinceBase.Add(time.Duration(i) * 30 * time.Second)
	}
	return cs
}

var sinceBase = time.Date(2026, 12, 18, 14, 0, 0, 0, time.UTC)

func TestSince(t *testing.T) {
	at := func(i int) time.Time { return sinceBase.Add(time.Duration(i) * 30 * time.Second) }
	tests := []struct {
		name      string
		checks    []Check
		wantStart time.Time
		wantAll   bool
	}{
		{"no checks yet", nil, time.Time{}, false},
		{"only unknown", timed(unknown, unknown), time.Time{}, false},
		// Nothing different in the buffer, so the real start may be earlier.
		{"same the whole time", timed(up, up, up), at(0), true},
		{"went down", timed(up, up, down, down), at(2), false},
		{"recovered", timed(down, down, up), at(2), false},
		// Slow is its own state: "slow since".
		{"up then degraded", timed(up, degraded, degraded), at(1), false},
		// A rate-limited check says nothing about the site, wherever it is.
		{"unknown newest is skipped", timed(up, down, down, unknown), at(1), false},
		{"unknown inside the run", timed(up, down, unknown, down), at(1), false},
		{"unknown before the run", timed(unknown, down, down), at(1), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start, all := since(tt.checks)
			if !start.Equal(tt.wantStart) || all != tt.wantAll {
				t.Errorf("since() = %v, %v; want %v, %v", start, all, tt.wantStart, tt.wantAll)
			}
		})
	}
}

// lat is one check with a status and a latency in milliseconds.
func lat(s probe.Status, ms int) Check {
	return Check{Status: s, Latency: time.Duration(ms) * time.Millisecond}
}

func TestResponseTime(t *testing.T) {
	ms := time.Millisecond
	tests := []struct {
		name     string
		checks   []Check
		wantAvg  time.Duration
		wantP95  time.Duration
		wantSome bool
	}{
		{"no checks yet", nil, 0, 0, false},
		{"only down", []Check{lat(down, 15000), lat(down, 15000)}, 0, 0, false},
		{"up only", []Check{lat(up, 100), lat(up, 200), lat(up, 300)}, 200 * ms, 300 * ms, true},
		// A timeout's latency is how long it took to give up, not a response time.
		{"down and unknown are left out", []Check{lat(up, 100), lat(down, 15000), lat(unknown, 9000), lat(up, 300)}, 200 * ms, 300 * ms, true},
		// Slow is still an answer, so it counts.
		{"degraded counts", []Check{lat(up, 100), lat(degraded, 10500)}, 5300 * ms, 10500 * ms, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			avg, p95, ok := responseTime(tt.checks)
			if avg != tt.wantAvg || p95 != tt.wantP95 || ok != tt.wantSome {
				t.Errorf("responseTime() = %v, %v, %v; want %v, %v, %v", avg, p95, ok, tt.wantAvg, tt.wantP95, tt.wantSome)
			}
		})
	}
}

func TestLastOutage(t *testing.T) {
	at := func(i int) time.Time { return sinceBase.Add(time.Duration(i) * 30 * time.Second) }
	withReason := func(cs []Check, i int, r probe.Reason) []Check { cs[i].Reason = r; return cs }
	tests := []struct {
		name   string
		checks []Check
		want   downtime
		wantOK bool
	}{
		{"no checks yet", nil, downtime{}, false},
		{"never down", timed(up, degraded, unknown, up), downtime{}, false},
		{"over", withReason(timed(up, down, down, up, up), 1, probe.ReasonTimeout),
			downtime{Start: at(1), End: at(3), Reason: probe.ReasonTimeout}, true},
		{"still down", withReason(timed(up, up, down, down), 2, probe.ReasonRefused),
			downtime{Start: at(2), Reason: probe.ReasonRefused}, true},
		// The newest of two outages is the one shown.
		{"newest wins", withReason(timed(down, down, up, down, down, up), 3, probe.ReasonDNS),
			downtime{Start: at(3), End: at(5), Reason: probe.ReasonDNS}, true},
		// UNKNOWN neither ends an outage nor counts as recovery.
		{"unknown inside", timed(up, down, unknown, down, up), downtime{Start: at(1), End: at(4)}, true},
		{"unknown after", timed(down, down, unknown, up), downtime{Start: at(0), End: at(3)}, true},
		// One failed check is a blip, not an outage.
		{"a blip", timed(up, down, up), downtime{}, false},
		{"a blip after one", timed(down, down, up, down, up), downtime{Start: at(0), End: at(2)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := lastOutage(tt.checks)
			if ok != tt.wantOK || !got.Start.Equal(tt.want.Start) || !got.End.Equal(tt.want.End) || got.Reason != tt.want.Reason {
				t.Errorf("lastOutage() = %+v, %v; want %+v, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestDaysLeft(t *testing.T) {
	now := sinceBase
	day := 24 * time.Hour
	tests := []struct {
		name   string
		expiry time.Time
		want   int
	}{
		{"30 days", now.Add(30 * day), 30},
		// Rounded down: 29.9 days is 29 full days left.
		{"just under 30", now.Add(30*day - time.Hour), 29},
		{"expires today", now.Add(time.Hour), 0},
		{"expired an hour ago", now.Add(-time.Hour), -1},
		{"expired", now.Add(-2 * day), -2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := daysLeft(tt.expiry, now); got != tt.want {
				t.Errorf("daysLeft() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestUnits(t *testing.T) {
	tests := map[string]template.HTML{
		"140 ms":   `140<span class="unit"> ms</span>`,
		"<1 ms":    `&lt;1<span class="unit"> ms</span>`,
		"99.9%":    `99.9<span class="unit">%</span>`,
		"just now": "just now",
		"–":        "–",
		"":         "",
	}
	for in, want := range tests {
		if got := units(in); got != want {
			t.Errorf("units(%q) = %s, want %s", in, got, want)
		}
	}
}

// Every state needs its own colour in the bars. Without one it looks like
// there was no check at all.
func TestEveryBarHasAColour(t *testing.T) {
	css, err := templateFiles.ReadFile("base.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range stateOf {
		if !strings.Contains(string(css), ".bars .b-"+state+"{background:") {
			t.Errorf("bars have no colour for %q", state)
		}
	}
}
