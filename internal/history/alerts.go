package history

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// OutageID tells outages apart. It stays the same when the site is renamed.
type OutageID struct {
	row   *row
	start int64 // Unix milliseconds.
}

// OutageEvent says that an outage started or ended.
type OutageEvent struct {
	ID    OutageID
	Name  string // The site's name at the time.
	Start time.Time
	// Why the first check failed.
	Reason probe.Reason
	End    time.Time // Zero while it's still down.
	// The site was removed. Nobody knows if it came back.
	Removed bool
	// The alert that it's down already went out, before a restart.
	DownSent bool
}

// OnOutage calls fn for every outage that starts or ends from now on. Before
// that, it calls fn for those from before the restart that still need an
// alert: sites that are down, and sites that came back after an alert said
// they were down.
//
// fn runs while a check is recorded, so it mustn't wait for anything or call
// the Writer. Call OnOutage once, before the first Record.
func (w *Writer) OnOutage(ctx context.Context, fn func(OutageEvent)) error {
	old, err := w.disk.unfinished(ctx)
	if err != nil {
		return fmt.Errorf("read outages for the alerts: %w", err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	listed := make(map[int64]*row, len(w.rows))
	for _, r := range w.rows {
		listed[r.id] = r
	}
	for _, o := range old {
		r, ok := listed[o.monitor]
		if !ok {
			// Removed from the file while it was down. StartWriter ends
			// these, but that may not be saved yet.
			if o.event.End.IsZero() {
				continue
			}
			r = &row{id: o.monitor}
		}
		o.event.ID = OutageID{r, o.event.Start.UnixMilli()}
		fn(o.event)
	}
	w.onOutage = fn
	return nil
}

// AlertSent notes that an alert went out, so a restart doesn't repeat it.
func (w *Writer) AlertSent(id OutageID, kind AlertKind) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.changes = append(w.changes, alertSent{id, kind, time.Now()})
}

// AlertKind says what an alert was about.
type AlertKind int

// The kinds of alerts.
const (
	DownAlert AlertKind = iota
	RecoveredAlert
)

type alertSent struct {
	outage OutageID
	kind   AlertKind
	at     time.Time
}

func (c alertSent) save(ctx context.Context, tx *changeTx) error {
	query := `UPDATE incidents SET down_sent_at = ? WHERE monitor_id = ? AND started_at = ?`
	if c.kind == RecoveredAlert {
		query = `UPDATE incidents SET recovered_sent_at = ? WHERE monitor_id = ? AND started_at = ?`
	}
	_, err := tx.ExecContext(ctx, query, c.at.UnixMilli(), tx.id(c.outage.row), c.outage.start)
	return err
}

// unfinishedOutage is an outage that may still need an alert. Its event has
// no ID yet.
type unfinishedOutage struct {
	monitor int64
	event   OutageEvent
}

// unfinished returns the outages that are still open, and those where only
// the first of the two alerts went out. One that's over without any alert is
// left out, or turning on alerts would report every outage there ever was.
func (d *DB) unfinished(ctx context.Context) ([]unfinishedOutage, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT m.id, m.name, i.started_at, i.ended_at, i.reason, i.down_sent_at IS NOT NULL
		FROM incidents i JOIN monitors m ON m.id = i.monitor_id
		WHERE i.ended_at IS NULL OR (i.ended_by = 'recovered' AND i.down_sent_at IS NOT NULL AND i.recovered_sent_at IS NULL)
		ORDER BY i.started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []unfinishedOutage
	for rows.Next() {
		var o unfinishedOutage
		var start int64
		var end sql.NullInt64
		if err := rows.Scan(&o.monitor, &o.event.Name, &start, &end, &o.event.Reason, &o.event.DownSent); err != nil {
			return nil, err
		}
		o.event.Start = time.UnixMilli(start)
		if end.Valid {
			o.event.End = time.UnixMilli(end.Int64)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
