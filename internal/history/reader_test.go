package history

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// What a restart does: everything recorded by the old process comes back in
// the new one.
func TestReplayAfterARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	base := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return base.Add(time.Duration(i) * time.Minute) }
	full := probe.Result{Status: probe.StatusDegraded, Reason: probe.ReasonCertExpiring, StatusCode: 200,
		Latency: 1500 * time.Microsecond, CertExpiry: time.Date(2027, 1, 27, 0, 0, 0, 0, time.UTC)}
	refused := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonRefused}
	// Same name as shop, so its checks must not end up under shop. It sorts
	// before shop's target, so a lookup by name alone would find it first.
	oldShop := scheduler.Monitor{Name: shop.Name, Target: "https://before.example.com"}

	db := openDB(t, path)
	w, err := db.StartWriter(t.Context(), []scheduler.Monitor{oldShop, shop, blog})
	if err != nil {
		t.Fatal(err)
	}
	w.Record(shop, up, at(0)) // The fourth newest, one more than asked for.
	w.Record(shop, full, at(1))
	w.Record(oldShop, up, at(2))
	w.Record(shop, refused, at(3))
	w.Record(shop, up, at(4))
	w.Record(blog, refused, at(5))
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	added := scheduler.Monitor{Name: "new", Target: "https://new.example.com"}
	var got []string
	err = openDB(t, path).Replay(t.Context(), []scheduler.Monitor{blog, added, shop}, 3,
		func(m scheduler.Monitor, res probe.Result, at time.Time) {
			got = append(got, line(m, res, at))
		})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		line(blog, refused, at(5)),
		line(shop, full, at(1)),
		line(shop, refused, at(3)),
		line(shop, up, at(4)),
	}
	if !slices.Equal(got, want) {
		t.Errorf("replayed:\n%q\nwant:\n%q", got, want)
	}
}

func TestReplayStopsWithItsContext(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := db.Replay(ctx, []scheduler.Monitor{shop}, 3, func(scheduler.Monitor, probe.Result, time.Time) {})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Replay = %v, want context canceled", err)
	}
}

// line shows everything that has to survive, with times in UTC so they compare
// by moment. A missing certificate date has to stay the zero time.
func line(m scheduler.Monitor, res probe.Result, at time.Time) string {
	return fmt.Sprint(m.Name, m.Target, res.Status, res.Reason, res.StatusCode, res.Latency, res.CertExpiry.UTC(), res.CertExpiry.IsZero(), at.UTC())
}

// saved opens a file with these checks of shop in it, and some of blog that
// must never show up.
func saved(t *testing.T, checks map[time.Time]probe.Result) *DB {
	t.Helper()
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	s, b := &row{}, &row{}
	if err := db.saveChanges(t.Context(), []change{siteChanged{s, siteOf(shop)}, siteChanged{b, siteOf(blog)}}); err != nil {
		t.Fatal(err)
	}
	var all []check
	for at, res := range checks {
		all = append(all, newCheck(s, res, at), newCheck(b, probe.Result{Status: probe.StatusDown, Latency: time.Hour}, at))
	}
	if err := db.saveChecks(t.Context(), all); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestUptimes(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 30, 0, 0, time.UTC)
	down, slow, unknown := probe.Result{Status: probe.StatusDown}, probe.Result{Status: probe.StatusDegraded}, probe.Result{Status: probe.StatusUnknown}
	db := saved(t, map[time.Time]probe.Result{
		now:                                                   up,
		now.Add(-time.Minute):                                 slow,
		now.Add(-2 * time.Minute):                             unknown,
		now.Add(-24 * time.Hour):                              down,
		now.Add(-24*time.Hour - 29*60e9):                      up, // Still in the first hour.
		now.Add(-24*time.Hour - 31*60e9):                      down,
		now.Add(-6 * 24 * time.Hour):                          up,
		now.Add(-8 * 24 * time.Hour):                          down,
		now.Add(-29*24*time.Hour - 4*time.Hour):               up,
		now.Add(-29*24*time.Hour - 4*time.Hour + time.Minute): up, // Same hour, not the first.
	})
	day := 24 * time.Hour
	got, first, err := db.Uptimes(t.Context(), shop, now, day, 7*day, 30*day)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Uptime{{3, 1}, {4, 2}, {6, 3}}; !slices.Equal(got, want) {
		t.Errorf("uptimes = %v, want %v", got, want)
	}
	if want := now.Add(-29*24*time.Hour - 4*time.Hour); !first.Equal(want) {
		t.Errorf("first = %s, want %s", first.UTC(), want)
	}

	// The cleanup deletes the old checks but keeps the totals.
	if _, err := db.sql.Exec(`DELETE FROM checks`); err != nil {
		t.Fatal(err)
	}
	_, first, err = db.Uptimes(t.Context(), shop, now, day)
	if want := time.Date(2026, 11, 20, 6, 0, 0, 0, time.UTC); err != nil || !first.Equal(want) {
		t.Errorf("first without checks = %s, %v; want %s", first.UTC(), err, want)
	}

	got, first, err = db.Uptimes(t.Context(), named(shop, "new"), now, day)
	if err != nil || !slices.Equal(got, []Uptime{{}}) || !first.IsZero() {
		t.Errorf("without history = %v, %v, %v; want nothing", got, first, err)
	}
}

func TestOutagesNewestFirst(t *testing.T) {
	db := saved(t, nil)
	if _, err := db.sql.Exec(`INSERT INTO incidents (monitor_id, started_at, ended_at, ended_by, reason) VALUES
		(1, 1000, 2000, 'recovered', 'DNS'), (1, 5000, NULL, NULL, 'REFUSED'), (1, 3000, 4000, 'removed', 'TIMEOUT'), (2, 6000, NULL, NULL, 'TLS')`); err != nil {
		t.Fatal(err)
	}
	open := Outage{Start: time.UnixMilli(5000), Reason: probe.ReasonRefused}
	removed := Outage{Start: time.UnixMilli(3000), End: time.UnixMilli(4000), Removed: true, Reason: probe.ReasonTimeout}
	over := Outage{Start: time.UnixMilli(1000), End: time.UnixMilli(2000), Reason: probe.ReasonDNS}
	for n, want := range map[int][]Outage{2: {open, removed}, 9: {open, removed, over}} {
		got, err := db.Outages(t.Context(), shop, n)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("newest %d = %+v\nwant %+v", n, got, want)
		}
	}
}

func TestGroups(t *testing.T) {
	start := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	took := func(s probe.Status, ms int) probe.Result {
		return probe.Result{Status: s, Latency: time.Duration(ms) * time.Millisecond}
	}
	db := saved(t, map[time.Time]probe.Result{
		start.Add(-time.Millisecond):                 took(probe.StatusUp, 999), // Before the first group.
		start:                                        took(probe.StatusUp, 100),
		start.Add(time.Minute):                       took(probe.StatusDegraded, 300),
		start.Add(2 * time.Minute):                   took(probe.StatusDown, 15000), // Doesn't count as response time.
		start.Add(3 * time.Minute):                   took(probe.StatusUnknown, 15000),
		start.Add(20 * time.Minute):                  took(probe.StatusDown, 1),
		start.Add(40*time.Minute - time.Millisecond): took(probe.StatusUp, 50),
		start.Add(40 * time.Minute):                  took(probe.StatusUp, 999), // After the last one.
	})
	got, err := db.Groups(t.Context(), shop, start, 10*time.Minute, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := []Group{{Answered: 2, Down: 1, Latency: 200 * time.Millisecond}, {}, {Down: 1}, {Answered: 1, Latency: 50 * time.Millisecond}}
	if !slices.Equal(got, want) {
		t.Errorf("groups = %+v\nwant %+v", got, want)
	}
}
