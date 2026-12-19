package history

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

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
)

// site is what makes a monitor the same one across restarts. A new target is
// a different site, even under the same name.
type site struct{ name, target string }

// check is one finished check on its way to the file.
type check struct {
	site       site
	status     probe.Status
	reason     probe.Reason
	statusCode int
	latency    time.Duration
	certExpiry time.Time // Zero unless the check spoke TLS.
	at         time.Time
}

// newCheck keeps the parts of a result that go into the file.
func newCheck(m scheduler.Monitor, res probe.Result, at time.Time) check {
	return check{
		site:       site{m.Name, m.Target},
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
	queue  chan check
	full   atomic.Int64 // Checks dropped because the queue was full.
	save   func(context.Context, []check) error
	cancel context.CancelFunc // Breaks off a save that's still running.
	done   chan struct{}      // Closed once everything is saved.
}

// StartWriter starts saving checks of the given monitors. Call Stop to save
// the last ones. ctx only covers the start: it usually ends when the program
// is asked to stop, and the checks that finish after that count too.
func (d *DB) StartWriter(ctx context.Context, monitors []scheduler.Monitor) (*Writer, error) {
	ids, err := d.addMonitors(ctx, monitors)
	if err != nil {
		return nil, fmt.Errorf("start history: %w", err)
	}
	return startWriter(ctx, func(ctx context.Context, checks []check) error {
		return d.saveChecks(ctx, ids, checks)
	}), nil
}

func startWriter(ctx context.Context, save func(context.Context, []check) error) *Writer {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	w := &Writer{queue: make(chan check, queueSize), save: save, cancel: cancel, done: make(chan struct{})}
	go w.run(ctx)
	return w
}

// Record hands over one finished check. It never waits: if the disk is so
// slow that the queue is full, the check is left out of the history. It must
// not be called after Stop.
func (w *Writer) Record(m scheduler.Monitor, res probe.Result, at time.Time) {
	select {
	case w.queue <- newCheck(m, res, at):
	default:
		w.full.Add(1)
	}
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
// closed and empty.
func (w *Writer) run(ctx context.Context) {
	defer close(w.done)
	tick := time.NewTicker(saveEvery)
	defer tick.Stop()
	var batch []check
	var lost losses
	flush := func() {
		if len(batch) > 0 {
			if err := w.save(ctx, batch); err != nil {
				lost.failed += int64(len(batch))
				lost.err = err
			}
			batch = batch[:0]
		}
		lost.full += w.full.Swap(0)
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
			flush()
			if time.Since(lost.logged) >= logEvery {
				lost.log()
			}
		}
	}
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
	if l.failed+l.full == 0 {
		return
	}
	slog.Error("history not saved", "save_failed", l.failed, "queue_full", l.full, "err", l.err)
	*l = losses{logged: time.Now()}
}

// addMonitors makes sure every monitor has a row, and returns the row ids.
func (d *DB) addMonitors(ctx context.Context, monitors []scheduler.Monitor) (map[site]int64, error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() // Does nothing after Commit.
	// The update changes nothing, but without one SQLite returns no id for a
	// row that's already there.
	add, err := tx.PrepareContext(ctx, `INSERT INTO monitors (name, target) VALUES (?, ?)
		ON CONFLICT DO UPDATE SET name = name RETURNING id`)
	if err != nil {
		return nil, err
	}
	defer add.Close()
	ids := make(map[site]int64, len(monitors))
	for _, m := range monitors {
		var id int64
		if err := add.QueryRowContext(ctx, m.Name, m.Target).Scan(&id); err != nil {
			return nil, err
		}
		ids[site{m.Name, m.Target}] = id
	}
	return ids, tx.Commit()
}

// saveChecks saves the checks and adds them to their hourly totals, in one
// transaction so the two can't disagree. A check of a site that isn't in ids
// is skipped: it was removed while its last check was running.
func (d *DB) saveChecks(ctx context.Context, ids map[site]int64, checks []check) error {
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
		id, ok := ids[c.site]
		if !ok {
			continue
		}
		expiry := sql.NullInt64{Int64: c.certExpiry.Unix(), Valid: !c.certExpiry.IsZero()}
		res, err := insert.ExecContext(ctx, id, c.at.UnixMilli(), string(c.status), string(c.reason), c.statusCode, c.latency.Microseconds(), expiry)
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
		h := hour{id, c.at.Truncate(time.Hour).Unix()}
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
