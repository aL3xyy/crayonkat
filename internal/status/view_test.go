package status

import (
	"reflect"
	"slices"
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

func TestSummary(t *testing.T) {
	mon := func(statuses ...probe.Status) MonitorStatus { return MonitorStatus{Checks: checks(statuses...)} }
	tests := []struct {
		name      string
		snap      []MonitorStatus
		wantText  string
		wantState string
	}{
		{"nothing checked yet", []MonitorStatus{mon(), mon()}, "Waiting for the first checks", "waiting"},
		{"all up", []MonitorStatus{mon(up), mon(down, up)}, "All systems up", "up"},
		// Only the latest check counts: a past failure is history, not now.
		{"one down", []MonitorStatus{mon(up), mon(up, down)}, "1 down", "down"},
		{"two down beats degraded", []MonitorStatus{mon(down), mon(down), mon(degraded)}, "2 down", "down"},
		{"degraded", []MonitorStatus{mon(up), mon(degraded)}, "1 degraded", "degraded"},
		// A monitor still waiting doesn't make the page look broken.
		{"waiting is ignored", []MonitorStatus{mon(up), mon()}, "All systems up", "up"},
		// UNKNOWN says nothing about the site, so it doesn't count as down.
		{"unknown is ignored", []MonitorStatus{mon(up), mon(unknown)}, "All systems up", "up"},
		// Every latest result UNKNOWN: there's no evidence either way, so
		// "All systems up" would be a lie.
		{"only unknown", []MonitorStatus{mon(up, unknown), mon()}, "Status unknown", "waiting"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, state := summary(tt.snap)
			if text != tt.wantText || state != tt.wantState {
				t.Errorf("summary() = %q, %q, want %q, %q", text, state, tt.wantText, tt.wantState)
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
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	last := func(st probe.Status, reason probe.Reason) MonitorStatus {
		return MonitorStatus{Name: "api", Checks: []Check{
			{Status: st, Reason: reason, Latency: 212400 * time.Microsecond, At: now.Add(-5 * time.Second)},
		}}
	}
	tests := []struct {
		name string
		mon  MonitorStatus
		want row
	}{
		{"waiting", MonitorStatus{Name: "api"},
			row{Name: "api", State: "waiting", Status: "Waiting for first check", Uptime: "–"}},
		{"up shows latency", last(up, ""),
			row{Name: "api", State: "up", Status: "UP", Latency: "212ms", Checked: "5s ago", Uptime: "100%"}},
		{"degraded shows latency", last(degraded, probe.ReasonSlow),
			row{Name: "api", State: "degraded", Status: "DEGRADED", Reason: "SLOW", Latency: "212ms", Checked: "5s ago", Uptime: "100%"}},
		// For DOWN and UNKNOWN the latency is only how long it took to give
		// up, so it's not shown as if it were the site's speed.
		{"down hides latency", last(down, probe.ReasonTimeout),
			row{Name: "api", State: "down", Status: "DOWN", Reason: "TIMEOUT", Checked: "5s ago", Uptime: "0%"}},
		{"unknown hides latency", last(unknown, probe.ReasonRateLimited),
			row{Name: "api", State: "unknown", Status: "UNKNOWN", Reason: "RATE_LIMITED", Checked: "5s ago", Uptime: "–"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildRow(tt.mon, now)
			got.Bar = nil // checked on its own below
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("buildRow() = %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestBuildRowBar(t *testing.T) {
	m := MonitorStatus{Checks: checks(up, down)}
	bar := buildRow(m, time.Now()).Bar
	// Always historySize wide, padded on the left, newest on the right.
	want := append(slices.Repeat([]string{"empty"}, historySize-2), "up", "down")
	if !slices.Equal(bar, want) {
		t.Errorf("bar = %v, want %v", bar, want)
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
