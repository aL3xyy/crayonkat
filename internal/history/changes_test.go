package history

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// named is the same site under another name.
func named(m scheduler.Monitor, name string) scheduler.Monitor {
	m.Name = name
	return m
}

func list(ms ...scheduler.Monitor) []scheduler.Monitor { return ms }

func renamed(from, to string) scheduler.Rename { return scheduler.Rename{From: from, To: to} }

// Every case starts with one check each for shop and blog, makes the changes
// with a check in between, and looks at what's in the file after the stop.
func TestListChanges(t *testing.T) {
	base := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return base.Add(time.Duration(i) * time.Minute) }
	none := scheduler.Rename{}
	store := named(shop, "store")
	// A second monitor on shop's target, so it can take over its name.
	twin := named(shop, "twin")
	moved := shop
	moved.Target = "https://new.example.com"
	movedStore := named(moved, "store")

	tests := []struct {
		name string
		do   func(w *Writer)
		want []string // name, target, checks and hourly total
	}{
		{"a new monitor is saved right away", func(w *Writer) {
			w.SetMonitors(list(shop, blog, twin), none)
			w.Record(twin, up, at(1))
		}, []string{"blog example.org 1 1", "shop example.com 1 1", "twin example.com 1 1"}},
		{"a rename keeps the history", func(w *Writer) {
			w.SetMonitors(list(store, blog), renamed("shop", "store"))
			w.Record(store, up, at(1))
			w.Record(shop, up, at(2)) // Late, under the old name.
		}, []string{"blog example.org 1 1", "store example.com 2 2"}},
		{"renamed twice before a save", func(w *Writer) {
			w.SetMonitors(list(store, blog), renamed("shop", "store"))
			w.Record(store, up, at(1))
			w.SetMonitors(list(named(shop, "market"), blog), renamed("store", "market"))
		}, []string{"blog example.org 1 1", "market example.com 2 2"}},
		{"added and renamed before a save", func(w *Writer) {
			w.SetMonitors(list(shop, blog, twin), none)
			w.Record(twin, up, at(1))
			w.SetMonitors(list(shop, blog, store), renamed("twin", "store"))
		}, []string{"blog example.org 1 1", "shop example.com 1 1", "store example.com 1 1"}},
		{"two monitors swap names", func(w *Writer) {
			w.SetMonitors(list(shop, blog, twin), none)
			w.Record(twin, up, at(1))
			w.Record(twin, up, at(2))
			w.SetMonitors(list(store, blog, twin), renamed("shop", "store"))
			w.SetMonitors(list(store, blog, shop), renamed("twin", "shop"))
			w.SetMonitors(list(twin, blog, shop), renamed("store", "twin"))
		}, []string{"blog example.org 1 1", "shop example.com 2 2", "twin example.com 1 1"}},
		{"the old name goes to a new monitor", func(w *Writer) {
			w.SetMonitors(list(store, blog), renamed("shop", "store"))
			w.SetMonitors(list(store, blog, shop), none)
		}, []string{"blog example.org 1 1", "shop example.com 0 0", "store example.com 1 1"}},
		// The removed shop's last check is still waiting when its row goes.
		{"renamed onto a removed monitor", func(w *Writer) {
			w.SetMonitors(list(shop, blog, twin), none)
			w.Record(twin, up, at(1))
			w.Record(twin, up, at(2))
			w.Record(shop, up, at(3))
			w.SetMonitors(list(blog, twin), none)
			w.SetMonitors(list(blog, shop), renamed("twin", "shop"))
		}, []string{"blog example.org 1 1", "shop example.com 2 2"}},
		{"a new target starts over", func(w *Writer) {
			w.SetMonitors(list(moved, blog), none)
			w.Record(moved, up, at(1))
			w.Record(shop, up, at(2))
		}, []string{"blog example.org 1 1", "shop example.com 1 1", "shop new.example.com 1 1"}},
		{"a new name and target start over", func(w *Writer) {
			w.SetMonitors(list(movedStore, blog), none)
		}, []string{"blog example.org 1 1", "shop example.com 1 1", "store new.example.com 0 0"}},
		{"removed and added back", func(w *Writer) {
			w.SetMonitors(list(blog), none)
			w.Record(shop, up, at(1)) // Finished after the removal.
			w.SetMonitors(list(blog, shop), none)
			w.Record(shop, up, at(2))
		}, []string{"blog example.org 1 1", "shop example.com 2 2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
			for _, do := range []func(w *Writer){
				func(w *Writer) { w.Record(shop, up, at(0)); w.Record(blog, up, at(0)) },
				tt.do,
			} {
				w, err := db.StartWriter(t.Context(), list(shop, blog))
				if err != nil {
					t.Fatal(err)
				}
				do(w)
				if err := w.Stop(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			wantRows(t, db, `SELECT name, replace(target, 'https://', ''),
				(SELECT count(*) FROM checks WHERE monitor_id = id),
				(SELECT ifnull(sum(up), 0) FROM hours WHERE monitor_id = id)
				FROM monitors ORDER BY name, target`, tt.want...)
		})
	}
}

// A renamed site's outages move along, and the replaced site's go.
func TestRenameOutages(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	a, b := &row{}, &row{}
	if err := db.saveChanges(t.Context(), []change{siteChanged{a, siteOf(shop)}, siteChanged{b, siteOf(named(shop, "twin"))}}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*row{a, b} {
		if _, err := db.sql.Exec(`INSERT INTO incidents (monitor_id, started_at, reason) VALUES (?, ?, 'DNS')`, r.id, r.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.saveChanges(t.Context(), []change{siteChanged{b, siteOf(shop)}}); err != nil {
		t.Fatal(err)
	}
	wantRows(t, db, `SELECT m.name, i.started_at FROM incidents i JOIN monitors m ON m.id = i.monitor_id`, "shop 2")
}

// A failed change must not leave an id behind that isn't in the file.
func TestChangesAreAllOrNothing(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	if _, err := db.sql.Exec(`CREATE TRIGGER no_blog BEFORE INSERT ON monitors WHEN NEW.name = 'blog' BEGIN SELECT RAISE(ABORT, 'no'); END`); err != nil {
		t.Fatal(err)
	}
	r := &row{}
	if err := db.saveChanges(t.Context(), []change{siteChanged{r, siteOf(shop)}, siteChanged{&row{}, siteOf(blog)}}); err == nil {
		t.Fatal("saveChanges worked, want an error")
	}
	if r.id != 0 {
		t.Errorf("id = %d after a failed save, want 0", r.id)
	}
	wantRows(t, db, `SELECT count(*) FROM monitors`, "0")
}

// flakyDisk is a real file whose list changes fail while broken.
type flakyDisk struct {
	*DB
	broken bool
}

func (f *flakyDisk) saveChanges(ctx context.Context, changes []change) error {
	if f.broken {
		return errors.New("disk full")
	}
	return f.DB.saveChanges(ctx, changes)
}

// A check can be lost, a rename can't.
func TestRenameIsTriedAgain(t *testing.T) {
	logs := captureLog(t)
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	store := named(shop, "store")
	synctest.Test(t, func(t *testing.T) {
		disk := &flakyDisk{DB: db}
		w := startFake(t, t.Context(), disk)
		disk.broken = true
		w.SetMonitors(list(store), renamed("shop", "store"))
		time.Sleep(saveEvery + time.Second)
		synctest.Wait()
		// Logged even though no check was lost.
		if !strings.Contains(logs.String(), "save changes: disk full") {
			t.Errorf("log = %q, want the failed rename", logs)
		}
		disk.broken = false
		w.Record(store, up, time.Now())
		if err := w.Stop(t.Context()); err != nil {
			t.Error(err)
		}
	})
	wantRows(t, db, `SELECT m.name, count(*) FROM checks c JOIN monitors m ON m.id = c.monitor_id`, "store 1")
}

// A commit can work and still report an error, so a change may be saved twice.
func TestRenameTwiceIsHarmless(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	r := &row{}
	rename := []change{siteChanged{r, siteOf(named(shop, "store"))}}
	if err := db.saveChanges(t.Context(), []change{siteChanged{r, siteOf(shop)}}); err != nil {
		t.Fatal(err)
	}
	if err := db.saveChecks(t.Context(), []check{newCheck(r, up, time.Now())}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.saveChanges(t.Context(), rename); err != nil {
			t.Fatal(err)
		}
	}
	wantRows(t, db, `SELECT m.name, count(*) FROM checks c JOIN monitors m ON m.id = c.monitor_id`, "store 1")
}

// busyDisk gets a rename while it's saving another change.
type busyDisk struct {
	fakeDisk
	during func()
	names  []string
}

func (b *busyDisk) saveChanges(_ context.Context, changes []change) error {
	for _, c := range changes {
		if s, ok := c.(siteChanged); ok { // The start has another one.
			b.names = append(b.names, s.site.name)
		}
	}
	if b.during != nil {
		b.during()
		b.during = nil
	}
	return nil
}

// Every change is saved once, also one that comes in during a save.
func TestChangeDuringASave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		disk := &busyDisk{}
		w := startFake(t, t.Context(), disk)
		disk.during = func() { w.SetMonitors(list(named(shop, "c")), renamed("b", "c")) }
		w.SetMonitors(list(named(shop, "b")), renamed("shop", "b"))
		time.Sleep(3 * saveEvery)
		if err := w.Stop(t.Context()); err != nil {
			t.Error(err)
		}
		if want := []string{"shop", "b", "c"}; !slices.Equal(disk.names, want) {
			t.Errorf("saved %v, want %v", disk.names, want)
		}
	})
}
