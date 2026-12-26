package history

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aL3xyy/crayonkat/internal/outage"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

const (
	// One save for many checks: SD cards wear out from writes, and a crash
	// loses a few seconds of history at most.
	saveEvery = 5 * time.Second
	// How many checks can wait while a save runs. At the biggest supported
	// load, 10,000 monitors every 10s, that covers a save of about 4s.
	queueSize = 4096
	// A full disk shouldn't be filled further by its own error messages.
	logEvery = time.Minute
	// How long saves have to fail before Trouble says so. A backup or an
	// antivirus can block the file for a moment.
	troubleAfter = time.Minute
	// How often old history is deleted.
	cleanEvery = time.Hour
)

// site is what makes a monitor the same one across restarts. A new target is
// a different site, even under the same name.
type site struct{ name, target string }

func siteOf(m scheduler.Monitor) site { return site{m.Name, m.Target} }

// check is one finished check on its way to the file.
type check struct {
	row        *row
	status     probe.Status
	reason     probe.Reason
	statusCode int
	latency    time.Duration
	certExpiry time.Time // Zero unless the check spoke TLS.
	at         time.Time
}

// newCheck keeps the parts of a result that go into the file.
func newCheck(r *row, res probe.Result, at time.Time) check {
	return check{
		row:        r,
		status:     res.Status,
		reason:     res.Reason,
		statusCode: res.StatusCode,
		latency:    res.Latency,
		certExpiry: res.CertExpiry,
		at:         at,
	}
}

// Writer saves checks in the background, so the scheduler never waits for
// the disk.
type Writer struct {
	mu       sync.Mutex
	rows     map[site]*row // The monitors in the list.
	changes  []change      // Not in the file yet.
	onOutage func(OutageEvent)
	onCert   func(CertEvent)
	trouble  error     // Why the last save failed, nil once one worked.
	failing  time.Time // The first save that failed since one worked.
	failed   time.Time // The last one.

	queue  chan check
	full   atomic.Int64 // Checks dropped because the queue was full.
	disk   disk
	cancel context.CancelFunc // Breaks off a save that's still running.
	done   chan struct{}      // Closed once everything is saved.
}

// disk is where a Writer saves to. Tests swap it for a slow or broken one.
type disk interface {
	states(context.Context) (map[int64]outage.State, error)
	unfinished(context.Context) ([]unfinishedOutage, error)
	certWarnings(ctx context.Context, now time.Time) (map[int64]map[int64]int, error)
	saveChanges(context.Context, []change) error
	saveChecks(context.Context, []check) error
	clean(ctx context.Context, now time.Time, listed map[int64]bool, after int64) (next int64, err error)
}

// StartWriter starts saving checks of the given monitors. Call Stop to save
// the last ones. ctx only covers the start: it usually ends when the program
// is asked to stop, and the checks that finish after that count too.
func (d *DB) StartWriter(ctx context.Context, monitors []scheduler.Monitor) (*Writer, error) {
	return startWriter(ctx, d, monitors)
}

func startWriter(ctx context.Context, d disk, monitors []scheduler.Monitor) (*Writer, error) {
	w := &Writer{queue: make(chan check, queueSize), disk: d, done: make(chan struct{}),
		onOutage: func(OutageEvent) {}, onCert: func(CertEvent) {}}
	w.SetMonitors(monitors, scheduler.Rename{})
	// Saved right here, so a file that can't be written is a startup error.
	if _, err := w.flushChanges(ctx); err != nil {
		return nil, fmt.Errorf("start history: %w", err)
	}
	if err := w.resume(ctx, monitors, time.Now()); err != nil {
		return nil, fmt.Errorf("start history: %w", err)
	}
	ctx, w.cancel = context.WithCancel(context.WithoutCancel(ctx))
	go w.run(ctx)
	return w, nil
}

// resume picks up where the last run stopped. An open outage goes on, and a
// failure right before the restart still counts towards a new one. Open
// outages of sites that aren't in the list anymore end here, or adding such a
// site back weeks later would continue one weeks-long outage. Certificate
// warnings that already went out aren't sent again.
func (w *Writer) resume(ctx context.Context, monitors []scheduler.Monitor, now time.Time) error {
	states, err := w.disk.states(ctx)
	if err != nil {
		return err
	}
	warned, err := w.disk.certWarnings(ctx, now)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.changes = append(w.changes, netLeftOpen{})
	for _, m := range monitors {
		r := w.rows[siteOf(m)]
		r.certs.warned = warned[r.id]
		if s := states[r.id]; s.Down || m.Recent(s.Since, now) {
			r.outage = s
		}
		delete(states, r.id)
	}
	for id, s := range states {
		if s.Down {
			w.changes = append(w.changes, outageEnded{&row{id: id}, now, endRemoved})
		}
	}
	return nil
}

// SetMonitors switches to a new list. renamed says which monitor, if any, is
// an old one under a new name; it keeps its history. A removed monitor's
// history stays in the file, but its open outage ends. Call it before the
// scheduler gets the list, or the first results of a new monitor are left out.
//
// It only notes the change and never waits for the disk. The change is saved
// with the next checks, and tried again until that works.
func (w *Writer) SetMonitors(monitors []scheduler.Monitor, renamed scheduler.Rename) {
	w.mu.Lock()
	defer w.mu.Unlock()
	rows := make(map[site]*row, len(monitors))
	for _, m := range monitors {
		s := siteOf(m)
		old := s
		if m.Name == renamed.To {
			old.name = renamed.From
		}
		r, ok := w.rows[old]
		if !ok {
			r = &row{}
		}
		if !ok || old != s {
			w.changes = append(w.changes, siteChanged{r, s})
		}
		rows[s] = r
		delete(w.rows, old)
	}
	for s, r := range w.rows {
		r.removed.Store(true)
		w.setCert(r, CertEvent{Site: SiteID{r}, Name: s.name})
		if r.outage.Down {
			now := time.Now()
			w.changes = append(w.changes, outageEnded{r, now, endRemoved})
			w.onOutage(OutageEvent{ID: OutageID{r, r.outage.Since.UnixMilli()}, Name: s.name,
				Start: r.outage.Since, Reason: r.outage.Reason, End: now, Removed: true})
		}
	}
	w.rows = rows
}

// Record hands over one finished check. It never waits: if the disk is so
// slow that the queue is full, the check is left out of the history. So is a
// check of a monitor that isn't in the list: it was removed or renamed while
// the check ran. It must not be called after Stop.
func (w *Writer) Record(m scheduler.Monitor, res probe.Result, at time.Time) {
	r := w.track(m, res, at)
	if r == nil {
		return
	}
	select {
	case w.queue <- newCheck(r, res, at):
	default:
		w.full.Add(1)
	}
}

// track finds the monitor's row, nil if it isn't in the list, and notes when an
// outage starts or ends and when its certificate is about to run out. That
// doesn't wait for a save, so it works with a full queue or a full disk too.
func (w *Writer) track(m scheduler.Monitor, res probe.Result, at time.Time) *row {
	w.mu.Lock()
	defer w.mu.Unlock()
	r, ok := w.rows[siteOf(m)]
	if !ok {
		return nil
	}
	w.trackCert(r, m.Name, res, at)
	last := r.outage
	next, ev := last.Next(res.Status, res.Reason, at)
	r.outage = next
	switch ev {
	case outage.Started:
		w.changes = append(w.changes, outageStarted{r, next})
		w.onOutage(OutageEvent{ID: OutageID{r, next.Since.UnixMilli()}, Name: m.Name, Start: next.Since, Reason: next.Reason})
	case outage.Ended:
		w.changes = append(w.changes, outageEnded{r, at, endRecovered})
		w.onOutage(OutageEvent{ID: OutageID{r, last.Since.UnixMilli()}, Name: m.Name, Start: last.Since, Reason: last.Reason, End: at})
	}
	return r
}

// Stop saves what's still waiting. When ctx ends first, the save is broken
// off and those checks are lost. Call it once.
func (w *Writer) Stop(ctx context.Context) error {
	defer w.cancel()
	close(w.queue)
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		w.cancel()
		<-w.done
		return fmt.Errorf("save the last checks: %w", ctx.Err())
	}
}

// run collects checks and saves them every few seconds, until the queue is
// closed and empty. Cleaning up happens in between, one small step per save.
func (w *Writer) run(ctx context.Context) {
	defer close(w.done)
	tick := time.NewTicker(saveEvery)
	defer tick.Stop()
	var batch []check
	var lost losses
	var cleaned int64       // The last monitor this round of cleaning got to.
	nextClean := time.Now() // Right away: the program may not run for an hour.
	flush := func() (ok bool) {
		saved, err := w.flush(ctx, batch)
		if err != nil {
			lost.failed += int64(len(batch))
			lost.err = err
		}
		w.note(saved, err)
		batch = batch[:0]
		lost.full += w.full.Swap(0)
		return err == nil
	}
	for {
		select {
		case c, ok := <-w.queue:
			if !ok {
				flush()
				lost.log()
				return
			}
			batch = append(batch, c)
		case <-tick.C:
			// Not after a failed save: a site that was just added back may not be
			// known by its id yet, and its history would count as a removed one's.
			if flush() && !time.Now().Before(nextClean) {
				var err error
				if cleaned, err = w.disk.clean(ctx, time.Now(), w.listed(), cleaned); err != nil {
					lost.err = fmt.Errorf("delete old history: %w", err)
				}
				if cleaned == 0 { // Done, or failed and not worth repeating every few seconds.
					nextClean = time.Now().Add(cleanEvery)
				}
			}
			if time.Since(lost.logged) >= logEvery {
				lost.log()
			}
		}
	}
}

// note keeps what Trouble says up to date. A round with nothing to save proves
// nothing.
func (w *Writer) note(saved bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case err != nil:
		w.failed = time.Now()
		if w.trouble == nil {
			w.failing = w.failed
		}
		w.trouble = err
	case saved:
		w.trouble = nil
	}
}

// Trouble says since when nothing could be saved, and why. The error is nil
// while saving works, and after a single save that failed: with one check a day
// it can take that long until the next one shows if it's over.
func (w *Writer) Trouble() (since time.Time, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.trouble == nil || w.failed.Sub(w.failing) < troubleAfter {
		return time.Time{}, nil
	}
	return w.failing, w.trouble
}

// flush saves the changes and then the checks, which need the rows that new
// monitors get. It says if there was anything to save.
func (w *Writer) flush(ctx context.Context, checks []check) (saved bool, err error) {
	changed, err := w.flushChanges(ctx)
	if err != nil || len(checks) == 0 {
		return changed, err
	}
	return true, w.disk.saveChecks(ctx, checks)
}

// flushChanges saves the list changes and outages, if there are any. Unlike
// checks, they're kept when that fails.
func (w *Writer) flushChanges(ctx context.Context) (saved bool, err error) {
	w.mu.Lock()
	changes := w.changes
	w.mu.Unlock()
	if len(changes) == 0 {
		return false, nil
	}
	if err := w.disk.saveChanges(ctx, changes); err != nil {
		return false, fmt.Errorf("save changes: %w", err)
	}
	// More can have come in during the save.
	w.mu.Lock()
	w.changes = w.changes[len(changes):]
	w.mu.Unlock()
	return true, nil
}

// listed returns the ids of the monitors in the list.
func (w *Writer) listed() map[int64]bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	ids := make(map[int64]bool, len(w.rows))
	for _, r := range w.rows {
		ids[r.id] = true
	}
	return ids
}

// losses counts the checks that didn't make it into the file since the last
// log line.
type losses struct {
	failed int64 // Their save failed.
	full   int64 // The queue was full.
	err    error // Why the last save failed.
	logged time.Time
}

func (l *losses) log() {
	if l.failed+l.full == 0 && l.err == nil {
		return
	}
	slog.Error("history not saved", "save_failed", l.failed, "queue_full", l.full, "err", l.err)
	*l = losses{logged: time.Now()}
}

// saveChecks saves the checks and adds them to their hourly totals, in one
// transaction so the two can't disagree. Checks of a removed site are
// skipped: a rename onto its old name may have deleted its row.
func (d *DB) saveChecks(ctx context.Context, checks []check) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // Does nothing after Commit.

	insert, err := tx.PrepareContext(ctx, `INSERT INTO checks
		(monitor_id, at, status, reason, status_code, latency_us, cert_expiry)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`)
	if err != nil {
		return err
	}
	defer insert.Close()

	type hour struct{ monitor, start int64 }
	type total struct{ up, down int }
	totals := make(map[hour]total)
	for _, c := range checks {
		if c.row.removed.Load() {
			continue
		}
		expiry := sql.NullInt64{Int64: c.certExpiry.Unix(), Valid: !c.certExpiry.IsZero()}
		res, err := insert.ExecContext(ctx, c.row.id, c.at.UnixMilli(), string(c.status), string(c.reason), c.statusCode, c.latency.Microseconds(), expiry)
		if err != nil {
			return err
		}
		// Two checks at the same millisecond only happen when the clock was
		// set back. The second isn't saved, so it can't count either.
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			continue
		}
		h := hour{c.row.id, c.at.Truncate(time.Hour).Unix()}
		t := totals[h]
		switch c.status {
		case probe.StatusUp, probe.StatusDegraded:
			t.up++
		case probe.StatusDown:
			t.down++
		default:
			continue // UNKNOWN says nothing about the site.
		}
		totals[h] = t
	}

	add, err := tx.PrepareContext(ctx, `INSERT INTO hours (monitor_id, hour, up, down) VALUES (?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET up = up + excluded.up, down = down + excluded.down`)
	if err != nil {
		return err
	}
	defer add.Close()
	for h, t := range totals {
		if _, err := add.ExecContext(ctx, h.monitor, h.start, t.up, t.down); err != nil {
			return err
		}
	}
	return tx.Commit()
}
