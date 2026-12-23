package status

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/history"
)

func TestMonthsOf(t *testing.T) {
	zone := time.FixedZone("IST", 5*3600+1800)
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, zone)
	out := func(start time.Time, took time.Duration, s connection.OutageState, c connection.Cause) connection.Outage {
		return connection.Outage{Start: start.UTC(), End: start.Add(took).UTC(), State: s, Cause: c}
	}
	got := monthsOf([]connection.Outage{
		out(now.Add(-40*time.Second), 5*time.Second, connection.Going, connection.Provider),
		out(time.Date(2026, 12, 21, 21, 5, 0, 0, zone), 134*time.Second, connection.Over, connection.Home),
		// Still November in UTC.
		out(time.Date(2026, 12, 1, 0, 30, 0, 0, zone), time.Hour, connection.Unseen, connection.NoConnection),
		out(time.Date(2026, 11, 30, 23, 59, 0, 0, zone), 26*time.Hour, connection.Over, connection.Provider),
	}, now)
	if len(got) != 2 || got[0].Name != "December 2026" || got[0].Sum != "2 outages, 2 min 54 s" || got[1].Sum != "1 outage, 1 d 2 h" {
		t.Fatalf("got %+v", got)
	}
	want := []netOutageRow{
		{When: "Today, 2:59 PM", Length: "40 s", Cause: "Your provider", Going: true},
		{When: "Yesterday, 9:05 PM", Length: "2 min 14 s", Cause: "Your router or WiFi"},
		{When: "Tue, Dec 1, 12:30 AM", Length: "at least 1 h", Cause: "This PC wasn't connected (not counted)"},
	}
	for i, r := range got[0].Rows {
		if r.ID = ""; r != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, r, want[i])
		}
	}

	var many []connection.Outage
	for i := range logRows + 7 {
		many = append(many, out(now.Add(-time.Duration(i)*time.Minute), 10*time.Second, connection.Over, connection.Provider))
	}
	if got := monthsOf(many, now); len(got) != 1 || len(got[0].Rows) != logRows || got[0].More != 7 || !strings.HasPrefix(got[0].Sum, "57 outages") {
		t.Errorf("many: %d months", len(got))
	}
}

func TestOutageLogOnPage(t *testing.T) {
	db, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{status: connection.Status{On: true}}
	page := func(path string) string {
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}, History: db})
		return do(h, "GET", path, nil).Body.String()
	}
	if body := page("/admin/connection"); !strings.Contains(body, "No outages so far.") {
		t.Error("no word about having no outages")
	}
	w, err := db.StartWriter(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	w.NetOutage(connection.Outage{Start: now.Add(-20 * time.Second), End: now.Add(-10 * time.Second), State: connection.Over, Cause: connection.Provider})
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Stopped in the middle of one, before its end is saved.
	if w, err = db.StartWriter(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	w.NetOutage(connection.Outage{Start: now.Add(-90 * time.Second), End: now.Add(-60 * time.Second), State: connection.Going, Cause: connection.NoConnection})
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if body := page("/admin/connection"); !strings.Contains(body, "Now, 1 min 3") {
		t.Error("doesn't show the one that's going on")
	}
	c.status.On = false
	if body := page("/admin/connection"); strings.Contains(body, "Now,") || !strings.Contains(body, "at least 30 s") {
		t.Error("still going after Stop")
	}
	c.status.On = true
	for _, path := range []string{"/admin/connection", "/admin/connection/live"} {
		if body := page(path); !strings.Contains(body, "Your provider</span>") || !strings.Contains(body, "1 outage, 10 s") {
			t.Errorf("%s doesn't show it", path)
		}
	}
	// Someone may stop it and still want to show the list to their provider.
	c.status = connection.Status{}
	if body := page("/admin/connection"); !strings.Contains(body, "1 outage, 10 s") {
		t.Error("gone after Stop")
	}
	if body := page("/"); strings.Contains(body, "1 outage") {
		t.Error("the public page shows it")
	}
}
