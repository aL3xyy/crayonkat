package status

import (
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/ping"
)

func TestPlayedByMonth(t *testing.T) {
	now := time.Date(2026, 12, 22, 20, 0, 0, 0, time.FixedZone("IST", 5*3600+1800))
	ms := time.Millisecond
	list := []connection.Session{
		{Start: now.Add(-time.Hour), End: now.Add(-10 * time.Second), State: connection.Going, Game: "CS2", Server: "cs2-bom2", Link: ping.WiFi, Spikes: 4, Causes: connection.SpikeCauses{WiFi: 3, Provider: 1}, Detour: connection.Detour{Ping: 138 * ms, NearPing: 64 * ms},
			Numbers: connection.Numbers{Measured: 3590, Lost: 11, Average: 31 * ms, Highest: 180 * ms}},
		{Start: now.Add(-25 * time.Hour), End: now.Add(-24 * time.Hour), State: connection.Unseen, Game: "Valorant"},
		{Start: now.Add(-24 * 30 * time.Hour), End: now.Add(-24*30*time.Hour + 90*time.Second), State: connection.Over, Game: "CS2", Server: "gone",
			Numbers: connection.Numbers{Measured: 90, Lost: 90}},
	}
	got := playedByMonth(list, now, true)
	if len(got) != 2 || got[0].Name != "December 2026" || got[0].Sum != "2 sessions, 2 h" || got[1].Sum != "1 session, 2 min" {
		t.Fatalf("months = %+v", got)
	}
	want := []playedRow{
		{ID: got[0].Rows[0].ID, Game: "CS2", Name: "CS2 Mumbai", When: "Today, 7:00 PM · 1 h · WiFi", Going: true,
			Ping: "31 ms", Worst: "180 ms", Loss: "0.3%", Spikes: "4", Causes: "3 were probably caused by your WiFi. 1 was probably caused by your provider.", Detour: "Your ping was 138 ms. Another server in the same city had 64 ms."},
		{ID: got[0].Rows[1].ID, Game: "Valorant", Name: "Valorant", When: "Yesterday, 7:00 PM · 1 h", Ping: "–", Worst: "–", Loss: "–", Spikes: "–"},
	}
	if !slices.Equal(got[0].Rows, want) {
		t.Errorf("got  %+v\nwant %+v", got[0].Rows, want)
	}
	if r := got[1].Rows[0]; r.Name != "CS2" || r.Loss != "100%" || r.Ping != "–" {
		t.Errorf("nothing came back: %+v", r)
	}
	if playedByMonth(list, now, false)[0].Rows[0].Going {
		t.Error("still going after Stop")
	}
}

func TestCausesText(t *testing.T) {
	for want, c := range map[string]connection.SpikeCauses{
		"":                                       {},
		"It was probably caused by your WiFi.":   {WiFi: 1},
		"All were probably caused by your WiFi.": {WiFi: 7},
		"It was too short to find the cause.":    {TooShort: 1},
		"All were too short to find the cause.":  {TooShort: 3},
		"2 were probably caused by your provider. 2 were too short to find the cause.":                                                               {Provider: 2, TooShort: 2},
		"1 was probably caused by your WiFi. 1 was too short to find the cause.":                                                                     {WiFi: 1, TooShort: 1},
		"1 was probably caused by your router or cable. 1 was probably caused by the route to the server.":                                           {Home: 1, GameServer: 1},
		"5 were probably caused by your home network or your provider. 2 were probably caused by your provider. 9 were too short to find the cause.": {HomeOrProvider: 5, Provider: 2, TooShort: 9},
	} {
		if got := causesText(c); got != want {
			t.Errorf("%+v: %q, want %q", c, got, want)
		}
	}
}

func TestLossText(t *testing.T) {
	for want, n := range map[string][2]int{"0%": {0, 100}, "<0.1%": {1, 5000}, "0.5%": {1, 200}, "10%": {10, 100}, "100%": {7, 7}} {
		if got := lossText(n[0], n[1]); got != want {
			t.Errorf("%d of %d: %q, want %q", n[0], n[1], got, want)
		}
	}
}

func TestGamesOnPage(t *testing.T) {
	db, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := db.StartWriter(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	w.NetGame(connection.Session{Start: now.Add(-2 * time.Hour), End: now.Add(-time.Hour), State: connection.Over, Game: "CS2", Server: "cs2-bom2",
		Numbers: connection.Numbers{Measured: 3600, Average: 33 * time.Millisecond, Highest: 40 * time.Millisecond}})
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{status: connection.Status{On: true, Follow: true, Playing: "Deadlock"}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}, History: db})
	body := do(h, "GET", "/admin/connection/live", nil).Body.String()
	for _, want := range []string{"You're playing Deadlock", "1 session, 1 h", "CS2 Mumbai", `aria-checked="true" name="on" value="0"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q on the page", want)
		}
	}
	for _, on := range []string{"0", "1"} {
		if rec := do(h, "POST", "/admin/connection/games", url.Values{"on": {on}}); rec.Code != 303 {
			t.Errorf("switch: %d", rec.Code)
		}
	}
	if !slices.Equal(c.done, []string{"follow false", "follow true"}) {
		t.Errorf("asked for %v", c.done)
	}
	c.status = connection.Status{}
	if body := do(h, "GET", "/admin/connection", nil).Body.String(); !strings.Contains(body, "1 session, 1 h") {
		t.Error("gone after Stop")
	}
	if body := do(h, "GET", "/", nil).Body.String(); strings.Contains(body, "1 session") {
		t.Error("the public page shows it")
	}
}
