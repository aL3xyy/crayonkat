package history

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

func TestNetOutages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	now := time.Unix(time.Now().Unix(), 0)
	at := func(ago time.Duration) time.Time { return now.Add(-ago) }
	run := func(outages ...connection.Outage) []connection.Outage {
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
		for _, o := range outages {
			w.NetOutage(o)
		}
		if err := w.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := db.clean(t.Context(), now, nil, 0); err != nil {
			t.Fatal(err)
		}
		got, err := db.NetOutages(t.Context(), at(400*24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	old := connection.Outage{Start: at(380 * 24 * time.Hour), End: at(379 * 24 * time.Hour), State: connection.Over, Cause: connection.Home}
	pc := connection.Outage{Start: at(5 * time.Hour), End: at(4 * time.Hour), State: connection.Over, Cause: connection.NoConnection}
	home := connection.Outage{Start: at(4 * time.Hour), End: at(3 * time.Hour), State: connection.Unseen, Cause: connection.Home}
	either := connection.Outage{Start: at(3 * time.Hour), End: at(2 * time.Hour), State: connection.Over, Cause: connection.HomeOrProvider}
	going := connection.Outage{Start: at(time.Hour), End: at(59 * time.Minute), State: connection.Going, Cause: connection.Home}
	later := going
	later.End, later.Cause = at(50*time.Minute), connection.Provider

	// Told twice about the last one, it's still one. The one from last year is
	// cleaned up.
	if got, want := run(old, pc, home, either, going, later), []connection.Outage{later, either, home, pc}; !slices.Equal(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	// After a power cut, nobody knows when it ended.
	later.State = connection.Unseen
	if got := run(); len(got) != 4 || got[0] != later {
		t.Errorf("after a restart: %+v", got)
	}
}
