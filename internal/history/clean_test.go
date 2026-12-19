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
)

func TestClean(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		every  time.Duration // between checks, the newest one at now-last
		n      int
		last   time.Duration
		listed bool
		// Checks, hourly totals and outages left, or "" when the monitor is
		// gone completely.
		want string
	}{
		// 48 hours of checks, and the one that's exactly that old.
		{"listed, often", 30 * time.Minute, 200, 0, true, "97 101 1"},
		{"removed, often", 30 * time.Minute, 200, 0, false, "97 101 1"},
		{"listed, once a day", day, 70, 0, true, "60 70 1"},
		{"removed, once a day", day, 70, 0, false, "3 70 1"},
		// Hourly totals end after 90 days, the last checks and outages don't.
		{"listed, old totals", day, 100, 0, true, "60 91 1"},
		{"listed, long off", time.Hour, 5, 91 * day, true, "5 0 1"},
		{"removed 3 days ago", time.Hour, 5, 3 * day, false, "0 5 1"},
		{"removed 91 days ago", time.Hour, 5, 91 * day, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
			r := &row{}
			if err := db.saveChanges(t.Context(), []change{siteChanged{r, siteOf(shop)}}); err != nil {
				t.Fatal(err)
			}
			var checks []check
			for i := range tt.n {
				checks = append(checks, newCheck(r, up, now.Add(-tt.last-time.Duration(i)*tt.every)))
			}
			if err := db.saveChecks(t.Context(), checks); err != nil {
				t.Fatal(err)
			}
			if _, err := db.sql.Exec(`INSERT INTO incidents (monitor_id, started_at, reason) VALUES (?, 0, 'DNS')`, r.id); err != nil {
				t.Fatal(err)
			}

			next, err := db.clean(t.Context(), now, map[int64]bool{r.id: tt.listed}, 0)
			if err != nil || next != 0 {
				t.Fatalf("clean = %d, %v; want it done", next, err)
			}
			var want []string
			if tt.want != "" {
				want = []string{tt.want}
			}
			wantRows(t, db, `SELECT (SELECT count(*) FROM checks), (SELECT count(*) FROM hours), (SELECT count(*) FROM incidents) FROM monitors`, want...)
			if tt.want != "" {
				// What's left is the newest.
				if left := queryInt(t, db.sql, `SELECT count(*) FROM checks`); left > 0 {
					newest := now.Add(-tt.last).UnixMilli()
					if got := queryInt(t, db.sql, `SELECT max(at) FROM checks`); int64(got) != newest {
						t.Errorf("newest = %d, want %d", got, newest)
					}
				}
			}
		})
	}
}

// A big cleanup is split up, so checks can be saved in between.
func TestCleanInSteps(t *testing.T) {
	const numbers = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?) `
	const addMonitors = numbers + `INSERT INTO monitors (id, name, target) SELECT i, i, i FROM n`
	const addChecks = numbers + `INSERT INTO checks (monitor_id, at, status, reason, status_code, latency_us) SELECT 1, i, 'UP', '', 0, 1 FROM n`
	tests := []struct {
		name             string
		monitors, checks int // All checks belong to monitor 1.
		want             []int64
	}{
		{"many rows", 2, cleanRows, []int64{1, 0}},
		{"many monitors", cleanMonitors + 1, 1, []int64{cleanMonitors, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
			if _, err := db.sql.Exec(addMonitors, tt.monitors); err != nil {
				t.Fatal(err)
			}
			if _, err := db.sql.Exec(addChecks, tt.checks); err != nil {
				t.Fatal(err)
			}
			var got []int64
			for next := int64(0); len(got) < len(tt.want); {
				var err error
				if next, err = db.clean(t.Context(), time.Now(), nil, next); err != nil {
					t.Fatal(err)
				}
				got = append(got, next)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("steps ended at %v, want %v", got, tt.want)
			}
			wantRows(t, db, `SELECT (SELECT count(*) FROM checks), (SELECT count(*) FROM monitors)`, "0 0")
		})
	}
}

// cleanDisk needs three steps per cleanup, and the second cleanup fails.
type cleanDisk struct {
	fakeDisk
	start time.Time
	calls []string
}

func (c *cleanDisk) clean(_ context.Context, now time.Time, listed map[int64]bool, after int64) (int64, error) {
	c.calls = append(c.calls, now.Sub(c.start).String())
	if len(c.calls) == 4 {
		return 0, errors.New("disk broken")
	}
	return (after + 1) % 3, nil
}

func TestWriterCleansEveryHour(t *testing.T) {
	logs := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		disk := &cleanDisk{start: time.Now()}
		w := startFake(t, t.Context(), disk)
		time.Sleep(2*time.Hour + time.Minute)
		if err := w.Stop(t.Context()); err != nil {
			t.Error(err)
		}
		// A step per save until it's done, then an hour later.
		want := []string{"5s", "10s", "15s", "1h0m15s", "2h0m15s", "2h0m20s", "2h0m25s"}
		if !slices.Equal(disk.calls, want) {
			t.Errorf("cleaned at %v, want %v", disk.calls, want)
		}
	})
	if n := strings.Count(logs.String(), "delete old history: disk broken"); n != 1 {
		t.Errorf("logged the failure %d times, want once:\n%s", n, logs)
	}
}

// The real file, through the writer: only monitors in the list keep 60 checks.
func TestWriterCleansWithItsList(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	old := time.Now().Add(-100 * time.Hour)
	w, err := db.StartWriter(t.Context(), list(shop, blog))
	if err != nil {
		t.Fatal(err)
	}
	w.Record(shop, up, old)
	w.Record(blog, up, old)
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	w, err = db.StartWriter(t.Context(), list(blog))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Stop(t.Context())
	if _, err := db.clean(t.Context(), time.Now(), w.listed(), 0); err != nil {
		t.Fatal(err)
	}
	wantRows(t, db, `SELECT m.name, (SELECT count(*) FROM checks WHERE monitor_id = m.id) FROM monitors m ORDER BY 1`, "blog 1", "shop 0")
}

// After a failed save the list in the file is out of date, so deleting by it
// could hit a site that was just added back.
func TestNoCleaningAfterAFailedSave(t *testing.T) {
	captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		disk := &cleanDisk{start: time.Now()}
		broken := true
		disk.save = func(context.Context) error {
			if broken {
				return errors.New("disk full")
			}
			return nil
		}
		w := startFake(t, t.Context(), disk)
		w.Record(shop, up, time.Now())
		time.Sleep(saveEvery + time.Second)
		synctest.Wait()
		if len(disk.calls) != 0 {
			t.Errorf("cleaned at %v after a failed save", disk.calls)
		}
		broken = false
		w.Record(shop, up, time.Now())
		time.Sleep(saveEvery)
		if err := w.Stop(t.Context()); err != nil {
			t.Error(err)
		}
		if len(disk.calls) != 1 {
			t.Errorf("cleaned %d times once saving works, want 1", len(disk.calls))
		}
	})
}
