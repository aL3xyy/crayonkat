package history

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/ping"
)

func TestNetGames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	now := time.Unix(time.Now().Unix(), 0)
	run := func(sessions ...connection.Session) []connection.Session {
		t.Helper()
		db, err := Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		w, err := db.StartWriter(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sessions {
			w.NetGame(s)
		}
		if err := w.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := db.clean(t.Context(), now, nil, 0); err != nil {
			t.Fatal(err)
		}
		got, err := db.NetGames(t.Context(), now.Add(-400*24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	old := connection.Session{Start: now.Add(-380 * 24 * time.Hour), End: now.Add(-379 * 24 * time.Hour), State: connection.Over, Game: "CS2"}
	empty := connection.Session{Start: now.Add(-3 * time.Hour), End: now.Add(-2 * time.Hour), State: connection.Over, Game: "Valorant"}
	going := connection.Session{Start: now.Add(-time.Hour), End: now.Add(-59 * time.Minute), State: connection.Going, Game: "CS2", Server: "cs2-bom2", Link: ping.WiFi,
		Numbers: connection.Numbers{Measured: 60, Lost: 1, Average: 30 * time.Millisecond, Highest: 41500 * time.Microsecond, Jitter: 1200 * time.Microsecond}, Spikes: 1, Causes: connection.SpikeCauses{WiFi: 1}}
	later := going
	later.End, later.Measured, later.Lost, later.Spikes, later.Average = now.Add(-58*time.Minute), 120, 2, 3, 35*time.Millisecond
	later.Detour = connection.Detour{Ping: 138 * time.Millisecond, NearPing: 64 * time.Millisecond}
	later.Causes = connection.SpikeCauses{WiFi: 1, Provider: 1, TooShort: 1}

	if got, want := run(old, empty, going, later), []connection.Session{later, empty}; !slices.Equal(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	// After a power cut, nobody knows when it ended.
	later.State = connection.Unseen
	if got := run(); len(got) != 2 || got[0] != later {
		t.Errorf("after a restart: %+v", got)
	}
}
