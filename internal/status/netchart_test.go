package status

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/history"
)

func TestNetChart(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	db, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := db.StartWriter(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i := range 3 { // Three minutes, the one before last with a spike and lost pings.
		pings := make([]connection.Ping, connection.PerMinute)
		for j := range pings {
			pings[j] = 400
		}
		if i == 1 {
			pings[0], pings[1] = 2000, connection.Lost
		}
		w.NetMinute(connection.Minute{Start: now.Truncate(time.Minute).Add(-time.Duration(i+20) * time.Minute).Unix(),
			Pings: map[string][]connection.Ping{"cs2-mumbai": pings}})
	}
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}

	b := box(connection.Good, 40, 0)
	b.Server.ID, b.Picked = "cs2-mumbai", true
	c := &fakeConnection{status: connection.Status{On: true, Servers: []connection.Box{b}, Game: b}, recent: map[string][]connection.Ping{
		// Not measured, usual, one spike of two seconds, usual, lost, another spike.
		"cs2-mumbai": {connection.NotMeasured, 400, 400, 1500, 1600, 400, 400, connection.Lost, 400, 400, 1200},
		"router":     {connection.Lost, connection.Lost},
	}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}, History: db})
	get := func(query string) (got netChart) {
		t.Helper()
		if err := json.Unmarshal(do(h, "GET", "/admin/connection/chart"+query, nil).Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	live := get("")
	if live.Place != "cs2-mumbai" || len(live.Places) != 3 || len(live.Points) != 11 || live.Points[0] != nil {
		t.Errorf("the picked server: %+v", live)
	}
	if live.Usual != 40 || live.Limit != 90 || live.Spikes != 2 || live.Worst != 160 || live.Lost != 10 {
		t.Errorf("sums: %+v", live)
	}
	if r := get("?place=router"); r.Place != "router" || r.Points[0].Average != nil || r.Lost != 100 || r.Spikes != 0 {
		t.Errorf("a silent router: %+v", r)
	}
	if got := get("?place=removed"); got.Place != "cs2-mumbai" {
		t.Errorf("a server that's gone: %s", got.Place)
	}

	for name, points := range map[string]int{"day": 144, "month": 180} {
		got := get("?range=" + name)
		if len(got.Points) != points || got.Worst != 200 || got.Lost != 0.6 || got.Spikes != 1 || got.Average < 40 || got.Average > 42 {
			t.Errorf("%s: %d points, %+v", name, len(got.Points), got)
		}
		if got.End <= now.Unix() || got.End > now.Unix()+got.Step+5 {
			t.Errorf("%s ends at %d, now is %d", name, got.End, now.Unix())
		}
	}
	if got := get("?range=day&place=router"); got.Average != 0 || got.Points[143] != nil {
		t.Errorf("nothing measured: %+v", got)
	}

	c.status.On = false
	if code := do(h, "GET", "/admin/connection/chart", nil).Code; code != 404 {
		t.Errorf("stopped: %d", code)
	}
}
