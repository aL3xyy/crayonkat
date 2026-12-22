package history

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

func TestNetMinutes(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	now := time.Now().Truncate(10 * time.Minute)
	minute := func(ago time.Duration, name string, from, to int, p connection.Ping) connection.Minute {
		pings := make([]connection.Ping, connection.PerMinute)
		for i := from; i < to; i++ {
			pings[i] = p
		}
		return connection.Minute{Start: now.Add(-ago).Unix(), Pings: map[string][]connection.Ping{name: pings}}
	}
	w, err := db.StartWriter(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	const day = 24 * time.Hour
	for _, m := range []connection.Minute{
		minute(100*day, "gone", 0, 60, 100),
		minute(100*day, "router", 0, 60, 100),
		minute(8*day, "router", 0, 60, 100),
		// Two halves of a minute, then the first one again, like after a save
		// that worked and wasn't noticed.
		minute(10*time.Minute, "router", 0, 30, 100),
		minute(10*time.Minute, "router", 30, 60, 300),
		minute(10*time.Minute, "router", 0, 30, 100),
		minute(9*time.Minute, "router", 0, 60, connection.Lost), // Must not pull the average down.
		minute(8*time.Minute, "router", 0, 20, 800),
		minute(0, "router", 0, 60, connection.Lost),
	} {
		w.NetMinute(m)
	}
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.clean(t.Context(), now, nil, 0); err != nil {
		t.Fatal(err)
	}

	got, err := db.NetParts(t.Context(), "router", now.Add(-time.Hour), 10*time.Minute)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	// 30 of 10 ms, 30 of 30 ms and 20 of 80 ms.
	want := NetPart{Start: now.Add(-10 * time.Minute), Sent: 140, Lost: 60, Average: 35 * time.Millisecond, Worst: 80 * time.Millisecond, Best: 20 * time.Millisecond}
	if got[0] != want {
		t.Errorf("got  %+v\nwant %+v", got[0], want)
	}
	if got[1].Average != 0 || got[1].Lost != 60 {
		t.Errorf("all lost: %+v", got[1])
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM net_places`:  1, // What's gone is gone completely.
		`SELECT count(*) FROM net_minutes`: 5, // 90 days
		`SELECT count(*) FROM net_seconds`: 4, // 7 days
	} {
		if got := queryInt(t, db.sql, query); got != want {
			t.Errorf("%s: %d, want %d", query, got, want)
		}
	}
}

// A disk that's full for days must not fill up the memory.
func TestNetMinutesDontPileUp(t *testing.T) {
	w := &Writer{}
	for range maxChanges + 10 {
		w.NetMinute(connection.Minute{})
	}
	if len(w.changes) != maxChanges || w.full.Load() != 10 {
		t.Errorf("%d waiting, %d left out", len(w.changes), w.full.Load())
	}
}
