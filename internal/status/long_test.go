package status

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/probe"
)

func TestUptimeOver(t *testing.T) {
	now := sinceBase
	long := now.Add(-80 * day)
	tests := []struct {
		name  string
		span  time.Duration
		up    history.Uptime
		first time.Time
		want  uptimeCell
	}{
		{"a full month", 30 * day, history.Uptime{Up: 43178, Down: 22}, long, uptimeCell{"30 days", "99.94%", "22 of 43200 checks failed"}},
		{"never rounded up to 100%", 7 * day, history.Uptime{Up: 99999, Down: 1}, long, uptimeCell{"7 days", "99.99%", "1 of 100000 checks failed"}},
		{"a young site", 30 * day, history.Uptime{Up: 100}, now.Add(-72 * time.Hour), uptimeCell{"30 days", "100%", "since 15 Dec 14:00"}},
		{"a day is in hours", day, history.Uptime{Up: 3, Down: 1}, now.Add(-2 * time.Hour), uptimeCell{"24 hours", "75%", "since 12:00"}},
		{"off the whole time", day, history.Uptime{}, long, uptimeCell{"24 hours", "–", "no checks"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := uptimeOver(tt.span, tt.up, tt.first, now); got != tt.want {
				t.Errorf("uptimeOver() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestOutageLine(t *testing.T) {
	now := sinceBase
	start := now.Add(-26 * time.Hour)
	tests := []struct {
		o    history.Outage
		want outageRow
	}{
		{history.Outage{Start: start, End: start.Add(12 * time.Minute), Reason: probe.ReasonDNS}, outageRow{"17 Dec 12:00", "12 min", "DNS lookup failed", false}},
		{history.Outage{Start: start, Reason: probe.ReasonTimeout}, outageRow{"17 Dec 12:00", "26 h, not over yet", "no answer in time", true}},
		{history.Outage{Start: start, End: start.Add(time.Hour), Removed: true, Reason: probe.ReasonTLS}, outageRow{"17 Dec 12:00", "1 h, then the site was removed", "certificate problem", false}},
	}
	for _, tt := range tests {
		if got := outageLine(tt.o, now); got != tt.want {
			t.Errorf("outageLine() = %+v, want %+v", got, tt.want)
		}
	}
}

func TestDayGroups(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 34, 0, 0, time.UTC)
	tests := []struct {
		interval, wantSize time.Duration
		wantN              int
		wantStart          time.Time
	}{
		// The last group is 10:30 to 10:40.
		{10 * time.Second, 10 * time.Minute, 144, time.Date(2026, 12, 18, 10, 40, 0, 0, time.UTC)},
		{5 * time.Minute, 10 * time.Minute, 144, time.Date(2026, 12, 18, 10, 40, 0, 0, time.UTC)},
		{15 * time.Minute, 30 * time.Minute, 48, time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)},
		{time.Hour, 2 * time.Hour, 12, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)},
		{6 * time.Hour, 0, 0, time.Time{}},
		{24 * time.Hour, 0, 0, time.Time{}},
	}
	for _, tt := range tests {
		start, size, n := dayGroups(tt.interval, now)
		if size != tt.wantSize || n != tt.wantN || !start.Equal(tt.wantStart) {
			t.Errorf("dayGroups(%s) = %s, %s, %d; want %s, %s, %d", tt.interval, start, size, n, tt.wantStart, tt.wantSize, tt.wantN)
		}
	}
}

// The whole way: checks go into a real file and come out on the page.
func TestDetailPageHistory(t *testing.T) {
	ms := monitors("shop", "new")
	db, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := db.StartWriter(t.Context(), ms)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	record := func(age time.Duration, status probe.Status, reason probe.Reason) {
		w.Record(ms[0], probe.Result{Status: status, Reason: reason, Latency: 80 * time.Millisecond}, now.Add(-age))
	}
	// 22 outages of two checks each, so the oldest two don't fit. The last one
	// was half an hour ago.
	for i := 21; i >= 0; i-- {
		age := time.Duration(i)*time.Hour + 30*time.Minute
		record(age, probe.StatusDown, probe.ReasonRefused)
		record(age-time.Minute, probe.StatusDown, probe.ReasonRefused)
		record(age-3*time.Minute, probe.StatusUp, "")
	}
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}

	get := func(h *history.DB, name string) string {
		rec := httptest.NewRecorder()
		Handler(NewStore(ms), Options{History: h}).ServeHTTP(rec, httptest.NewRequest("GET", "/m/"+name, nil))
		return rec.Body.String()
	}
	body := get(db, "shop")
	for _, want := range []string{"Uptime, 24 hours", "Uptime, 30 days", "33.33%", "Last 24 hours", "average per 10 min", "Failed checks", "The newest 20"} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	if n := strings.Count(body, "<td>3 min</td><td>connection refused</td>"); n != 20 {
		t.Errorf("page lists %d outages, want 20", n)
	}
	// One shade per outage, none where there was no check.
	if n := strings.Count(body, `class="gap"`); n != 22 {
		t.Errorf("chart has %d shades, want 22", n)
	}
	// Another monitor's history must not show up, and neither may empty boxes.
	if body := get(db, "new"); strings.Contains(body, "Uptime, ") || strings.Contains(body, "Outages") {
		t.Error("a monitor without history has history sections")
	}

	// A broken file costs the history, not the page.
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if body := get(db, "shop"); !strings.Contains(body, "can't be read") && !strings.Contains(body, "can&#39;t be read") || !strings.Contains(body, "Check settings") {
		t.Error("page doesn't say that the history can't be read")
	}
}

// Both a line and a shade: a failure in a group is never averaged away.
func TestChartKeepsFailures(t *testing.T) {
	ok := slot{answered: true, latency: 100 * time.Millisecond}
	mixed := ok
	mixed.down = true
	c, _ := drawChart([]slot{ok, mixed, ok, {}, ok})
	if len(c.Runs) != 2 || len(c.Gaps) != 1 || c.Gaps[0].X != "73.8" || c.Gaps[0].W != "147.5" {
		t.Errorf("chart = %+v, want two lines and one shade over the second slot", c)
	}
}
