package history

import (
	"net/netip"
	"path/filepath"
	"reflect"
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
	later.Detour = connection.Detour{Ping: 138 * time.Millisecond, NearPing: 64 * time.Millisecond, At: now.Add(-time.Hour).UTC(), Address: netip.MustParseAddr("203.0.113.9"), Tunnel: true,
		Routers: []connection.Router{{Address: netip.MustParseAddr("192.168.1.1"), Ping: time.Millisecond}, {}}}
	later.Causes = connection.SpikeCauses{WiFi: 1, Provider: 1, TooShort: 1}

	if got, want := run(old, empty, going, later), []connection.Session{later, empty}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	// After a power cut, nobody knows when it ended.
	later.State = connection.Unseen
	if got := run(); len(got) != 2 || !reflect.DeepEqual(got[0], later) {
		t.Errorf("after a restart: %+v", got)
	}
}

// A new game takes the place of the oldest one.
func TestNetGamesKeepsTheNewest(t *testing.T) {
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := db.StartWriter(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(time.Now().Unix(), 0)
	for i := range KeepNetGames + 3 {
		start := now.Add(-time.Duration(i) * time.Hour)
		w.NetGame(connection.Session{Start: start, End: start.Add(time.Minute), State: connection.Over, Game: "CS2"})
	}
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, when := range []string{"before a cleanup", "after it"} {
		got, err := db.NetGames(t.Context(), now.Add(-48*time.Hour))
		if err != nil || len(got) != KeepNetGames || !got[0].Start.Equal(now) || !got[9].Start.Equal(now.Add(-9*time.Hour)) {
			t.Errorf("%s: %d games, %v", when, len(got), err)
		}
		if _, err := db.clean(t.Context(), now, nil, 0); err != nil {
			t.Fatal(err)
		}
	}
	var saved int
	if err := db.sql.QueryRow("SELECT count(*) FROM net_games").Scan(&saved); err != nil || saved != KeepNetGames {
		t.Errorf("%d saved, %v", saved, err)
	}
}

// The last detours stay, also when their games are no longer among the last ones.
func TestDetours(t *testing.T) {
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := db.StartWriter(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(time.Now().Unix(), 0)
	const games = KeepNetGames + KeepDetours + 2
	for i := range games {
		start := now.Add(-time.Duration(i) * time.Hour)
		s := connection.Session{Start: start, End: start.Add(time.Minute), State: connection.Over, Game: "CS2"}
		if i >= KeepNetGames {
			s.Detour = connection.Detour{Ping: 138 * time.Millisecond, NearPing: 64 * time.Millisecond}
		}
		w.NetGame(s)
	}
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 2 { // Before and after a cleanup.
		got, err := db.Detours(t.Context(), now.Add(-48*time.Hour))
		if err != nil || len(got) != KeepDetours || !got[0].Start.Equal(now.Add(-KeepNetGames*time.Hour)) {
			t.Fatalf("%d detours, %v", len(got), err)
		}
		if _, err := db.clean(t.Context(), now, nil, 0); err != nil {
			t.Fatal(err)
		}
	}
	list, err := db.NetGames(t.Context(), now.Add(-48*time.Hour))
	if err != nil || len(list) != KeepNetGames || list[0].Detour.Ping != 0 {
		t.Errorf("%d games, %v", len(list), err)
	}
	var saved int
	if err := db.sql.QueryRow("SELECT count(*) FROM net_games").Scan(&saved); err != nil || saved != KeepNetGames+KeepDetours {
		t.Errorf("%d saved, %v", saved, err)
	}
}
