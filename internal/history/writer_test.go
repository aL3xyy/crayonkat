package history

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/outage"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

var (
	shop = scheduler.Monitor{Name: "shop", Target: "https://example.com", Interval: time.Minute}
	blog = scheduler.Monitor{Name: "blog", Target: "https://example.org", Interval: time.Minute}
	up   = probe.Result{Status: probe.StatusUp}
)

// fakeDisk stands in for the database, so a test can make saving slow or
// broken. It remembers how many checks each save that worked got.
type fakeDisk struct {
	mu    sync.Mutex
	saves []int
	save  func(ctx context.Context) error // nil means every save works
}

func (f *fakeDisk) states(context.Context) (map[int64]outage.State, error) { return nil, nil }

func (f *fakeDisk) unfinished(context.Context) ([]unfinishedOutage, error) { return nil, nil }

func (f *fakeDisk) certWarnings(context.Context, time.Time) (map[int64]map[int64]int, error) {
	return nil, nil
}

func (f *fakeDisk) saveChanges(context.Context, []change) error { return nil }

func (f *fakeDisk) clean(context.Context, time.Time, map[int64]bool, int64) (int64, error) {
	return 0, nil
}

func (f *fakeDisk) saveChecks(ctx context.Context, checks []check) error {
	if f.save != nil {
		if err := f.save(ctx); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves = append(f.saves, len(checks))
	return nil
}

func (f *fakeDisk) got() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.saves)
}

func startFake(t *testing.T, ctx context.Context, d disk) *Writer {
	t.Helper()
	w, err := startWriter(ctx, d, []scheduler.Monitor{shop})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestWriterSavesInBatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		disk := &fakeDisk{}
		w := startFake(t, t.Context(), disk)
		for range 3 {
			w.Record(shop, up, time.Now())
		}
		time.Sleep(saveEvery - time.Second)
		synctest.Wait()
		if got := disk.got(); len(got) != 0 {
			t.Errorf("saves before %s = %v, want none", saveEvery, got)
		}
		time.Sleep(2 * time.Second)
		w.Record(shop, up, time.Now())
		// Long enough for several more rounds, which have nothing to save.
		time.Sleep(4 * saveEvery)
		synctest.Wait()
		if got, want := disk.got(), []int{3, 1}; !slices.Equal(got, want) {
			t.Errorf("saves = %v, want %v", got, want)
		}

		w.Record(shop, up, time.Now())
		if err := w.Stop(t.Context()); err != nil {
			t.Errorf("Stop: %v", err)
		}
		if got, want := disk.got(), []int{3, 1, 1}; !slices.Equal(got, want) {
			t.Errorf("saves after Stop = %v, want %v", got, want)
		}
	})
}

// The scheduler calls Record from its only goroutine, so a stuck disk must
// never hold it up.
func TestRecordNeverWaits(t *testing.T) {
	logs := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		unstick := make(chan struct{})
		disk := &fakeDisk{save: func(context.Context) error { <-unstick; return nil }}
		w := startFake(t, t.Context(), disk)
		w.Record(shop, up, time.Now())
		time.Sleep(saveEvery + time.Second) // Now the first save is stuck.

		start := time.Now()
		for range queueSize + 7 {
			w.Record(shop, up, time.Now())
		}
		// Fake time only moves when everything is waiting.
		if waited := time.Since(start); waited != 0 {
			t.Errorf("Record waited %s", waited)
		}

		close(unstick)
		if err := w.Stop(t.Context()); err != nil {
			t.Errorf("Stop: %v", err)
		}
		if got, want := disk.got(), []int{1, queueSize}; !slices.Equal(got, want) {
			t.Errorf("saves = %v, want %v", got, want)
		}
	})
	if !strings.Contains(logs.String(), "queue_full=7") {
		t.Errorf("log = %q, want queue_full=7", logs)
	}
}

func TestFailedSaves(t *testing.T) {
	logs := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		broken := true
		disk := &fakeDisk{}
		disk.save = func(context.Context) error {
			disk.mu.Lock()
			defer disk.mu.Unlock()
			if broken {
				return errors.New("disk full")
			}
			return nil
		}
		w := startFake(t, t.Context(), disk)
		// Three minutes with one check per save, all failing.
		for range int(3 * time.Minute / saveEvery) {
			w.Record(shop, up, time.Now())
			time.Sleep(saveEvery)
		}
		synctest.Wait()
		disk.mu.Lock()
		broken = false
		disk.mu.Unlock()
		w.Record(shop, up, time.Now())
		if err := w.Stop(t.Context()); err != nil {
			t.Errorf("Stop: %v", err)
		}
		// A failed check isn't tried again, or a full disk would fill the memory.
		if got, want := disk.got(), []int{1}; !slices.Equal(got, want) {
			t.Errorf("saves = %v, want %v", got, want)
		}
	})
	// Right away, after one and two minutes, and the rest on Stop.
	if lines := strings.Count(logs.String(), "disk full"); lines != 4 {
		t.Errorf("logged %d times in 3 minutes, want 4:\n%s", lines, logs)
	}
	if got, want := sumOf(t, logs.String(), "save_failed="), int(3*time.Minute/saveEvery); got != want {
		t.Errorf("save_failed adds up to %d, want %d", got, want)
	}
}

func TestStopGivesUpAtItsDeadline(t *testing.T) {
	logs := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		disk := &fakeDisk{save: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
		w := startFake(t, t.Context(), disk)
		w.Record(shop, up, time.Now())

		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		start := time.Now()
		if err := w.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Stop = %v, want deadline exceeded", err)
		}
		if took := time.Since(start); took != 3*time.Second {
			t.Errorf("Stop took %s, want 3s", took)
		}
	})
	if !strings.Contains(logs.String(), "save_failed=1") {
		t.Errorf("log = %q, want save_failed=1", logs)
	}
}

// The context given to StartWriter ends when the program is asked to stop.
// The results that come in after that still have to be saved.
func TestWriterOutlivesItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		disk := &fakeDisk{save: func(ctx context.Context) error { return ctx.Err() }}
		ctx, cancel := context.WithCancel(t.Context())
		w := startFake(t, ctx, disk)
		cancel()
		w.Record(shop, up, time.Now())
		if err := w.Stop(t.Context()); err != nil {
			t.Errorf("Stop: %v", err)
		}
		if got, want := disk.got(), []int{1}; !slices.Equal(got, want) {
			t.Errorf("saves = %v, want %v", got, want)
		}
	})
}

func TestWriterSavesToTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	expiry := time.Date(2027, 1, 27, 0, 0, 0, 0, time.UTC)
	// An Indian half-hour offset: hours are counted in UTC, so the local
	// 15:30 is the start of one.
	at := time.Date(2026, 12, 19, 15, 29, 59, 0, time.FixedZone("IST", 5*3600+1800))

	db := openDB(t, path)
	w, err := db.StartWriter(t.Context(), []scheduler.Monitor{shop, blog})
	if err != nil {
		t.Fatal(err)
	}
	w.Record(shop, probe.Result{Status: probe.StatusDegraded, Reason: probe.ReasonCertExpiring, StatusCode: 200, Latency: 1500 * time.Microsecond, CertExpiry: expiry}, at)
	w.Record(shop, probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout}, at.Add(time.Second))
	w.Record(shop, up, at.Add(2*time.Second))
	w.Record(shop, probe.Result{Status: probe.StatusUnknown, Reason: probe.ReasonRateLimited}, at.Add(3*time.Second))
	w.Record(shop, up, at.Add(2*time.Second)) // The clock was set back: same time again.
	w.Record(blog, up, at)
	w.Record(scheduler.Monitor{Name: "shop", Target: "https://old.example.com"}, up, at) // Not in the list.
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}

	wantRows(t, db, `SELECT m.name, c.at, c.status, c.reason, c.status_code, c.latency_us, ifnull(c.cert_expiry, '-')
		FROM checks c JOIN monitors m ON m.id = c.monitor_id ORDER BY m.name, c.at`,
		"blog 1797674399000 UP  0 0 -",
		"shop 1797674399000 DEGRADED CERT_EXPIRING 200 1500 1801008000",
		"shop 1797674400000 DOWN TIMEOUT 0 0 -",
		"shop 1797674401000 UP  0 0 -",
		"shop 1797674402000 UNKNOWN RATE_LIMITED 0 0 -",
	)
	wantRows(t, db, `SELECT m.name, h.hour, h.up, h.down FROM hours h JOIN monitors m ON m.id = h.monitor_id ORDER BY m.name, h.hour`,
		"blog 1797670800 1 0",
		"shop 1797670800 1 0",
		"shop 1797674400 1 1",
	)

	// A second start finds the same sites and adds to the same hour.
	w, err = db.StartWriter(t.Context(), []scheduler.Monitor{blog, shop})
	if err != nil {
		t.Fatal(err)
	}
	w.Record(shop, up, at.Add(time.Minute))
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantRows(t, db, `SELECT count(*) FROM monitors`, "2")
	wantRows(t, db, `SELECT sum(up), sum(down) FROM hours h JOIN monitors m ON m.id = h.monitor_id WHERE m.name = 'shop'`, "3 1")
}

func TestSaveIsAllOrNothing(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	r := &row{}
	if err := db.saveChanges(t.Context(), []change{siteChanged{r, siteOf(shop)}}); err != nil {
		t.Fatal(err)
	}
	// An id that isn't in the file, so the second insert fails.
	now := time.Now()
	if err := db.saveChecks(t.Context(), []check{newCheck(r, up, now), newCheck(&row{id: 999}, up, now)}); err == nil {
		t.Fatal("saveChecks worked, want an error")
	}
	wantRows(t, db, `SELECT (SELECT count(*) FROM checks), (SELECT count(*) FROM hours)`, "0 0")
}

// wantRows compares a query's rows, with the columns joined by spaces.
func wantRows(t *testing.T, db *DB, query string, want ...string) {
	t.Helper()
	rows, err := db.sql.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		vals := make([]string, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		got = append(got, strings.Join(vals, " "))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// captureLog collects what's logged until the test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	return &buf
}

// sumOf adds up every number that follows key in a log.
func sumOf(t *testing.T, log, key string) int {
	t.Helper()
	total := 0
	for _, part := range strings.Split(log, key)[1:] {
		digits, _, _ := strings.Cut(part, " ")
		n, err := strconv.Atoi(digits)
		if err != nil {
			t.Fatal(err)
		}
		total += n
	}
	return total
}

func TestTrouble(t *testing.T) {
	captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		var broken error
		disk := &fakeDisk{}
		disk.save = func(context.Context) error {
			disk.mu.Lock()
			defer disk.mu.Unlock()
			return broken
		}
		set := func(err error) { disk.mu.Lock(); broken = err; disk.mu.Unlock() }
		w := startFake(t, t.Context(), disk)
		save := func(times int) {
			for range times {
				w.Record(shop, up, time.Now())
				time.Sleep(saveEvery)
				synctest.Wait()
			}
		}
		wait := func(d time.Duration) { time.Sleep(d); synctest.Wait() }
		check := func(when string, want error) {
			t.Helper()
			if _, err := w.Trouble(); err != want {
				t.Errorf("%s: got %v, want %v", when, err, want)
			}
		}
		full := errors.New("disk full")

		save(1)
		check("all is fine", nil)
		// A backup can block the file for a moment. With one check an hour,
		// nothing is saved for a long time after that, and nothing is wrong.
		set(full)
		save(1)
		wait(time.Hour)
		check("one failed save, an hour ago", nil)
		save(1)
		check("the next one failed too", full)
		set(nil)
		wait(saveEvery)
		check("nothing was saved since", full)
		save(1)
		check("saved again", nil)

		set(full)
		first := time.Now()
		save(int(3 * troubleAfter / saveEvery))
		if since, err := w.Trouble(); err != full || since.Sub(first) > saveEvery {
			t.Errorf("since %v, %v, want since the first one, %v", since, err, first)
		}
		// A change to the list reaches the file as well.
		set(nil)
		w.SetMonitors(nil, scheduler.Rename{})
		w.SetMonitors(list(blog), scheduler.Rename{})
		wait(saveEvery)
		check("a change was saved", nil)
		if err := w.Stop(t.Context()); err != nil {
			t.Error(err)
		}
	})
}
