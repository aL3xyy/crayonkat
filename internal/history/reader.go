package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// Replay hands the newest n checks of each monitor to record, oldest first,
// as if they were just coming in. That's how the status page gets its recent
// checks back after a restart. A monitor without history is left out.
func (d *DB) Replay(ctx context.Context, monitors []scheduler.Monitor, n int, record scheduler.ResultFunc) error {
	// Newest first to find the last n, then turned around.
	recent, err := d.sql.PrepareContext(ctx, `SELECT * FROM (
			SELECT at, status, reason, status_code, latency_us, cert_expiry FROM checks
			WHERE monitor_id = (SELECT id FROM monitors WHERE name = ? AND target = ?)
			ORDER BY at DESC LIMIT ?
		) ORDER BY at`)
	if err != nil {
		return fmt.Errorf("read history: %w", err)
	}
	defer recent.Close()
	for _, m := range monitors {
		if err := replay(ctx, recent, m, n, record); err != nil {
			return fmt.Errorf("read history of %s: %w", m.Name, err)
		}
	}
	return nil
}

func replay(ctx context.Context, recent *sql.Stmt, m scheduler.Monitor, n int, record scheduler.ResultFunc) error {
	rows, err := recent.QueryContext(ctx, m.Name, m.Target, n)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var at, latency int64
		var expiry sql.NullInt64
		res := probe.Result{Target: m.Target}
		if err := rows.Scan(&at, &res.Status, &res.Reason, &res.StatusCode, &latency, &expiry); err != nil {
			return err
		}
		res.Latency = time.Duration(latency) * time.Microsecond
		if expiry.Valid {
			res.CertExpiry = time.Unix(expiry.Int64, 0)
		}
		record(m, res, time.UnixMilli(at))
	}
	return rows.Err()
}

// Uptime counts the checks of a span, by whether the site answered. UNKNOWN
// checks say nothing about the site, so they're in neither.
type Uptime struct {
	Up, Down int
}

// Uptimes adds up the checks of the last spans, one result per span. Every
// span starts on a full hour, so it can include up to an hour more. first is
// when the oldest check that counts finished, zero without any. Once that check
// is deleted, it's the start of its hour.
func (d *DB) Uptimes(ctx context.Context, m scheduler.Monitor, now time.Time, spans ...time.Duration) (ups []Uptime, first time.Time, err error) {
	ups, first, err = d.uptimes(ctx, m, now, spans)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("read uptime of %s: %w", m.Name, err)
	}
	return ups, first, nil
}

func (d *DB) uptimes(ctx context.Context, m scheduler.Monitor, now time.Time, spans []time.Duration) ([]Uptime, time.Time, error) {
	var id, at int64
	err := d.sql.QueryRowContext(ctx, `SELECT id, ifnull((SELECT min(at) FROM checks WHERE monitor_id = id AND at >= first AND at < first + 3600000), first)
		FROM (SELECT m.id, min(h.hour) * 1000 AS first FROM monitors m JOIN hours h ON h.monitor_id = m.id WHERE m.name = ? AND m.target = ? GROUP BY m.id)`,
		m.Name, m.Target).Scan(&id, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return make([]Uptime, len(spans)), time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	var ups []Uptime
	for _, span := range spans {
		var u Uptime
		err := d.sql.QueryRowContext(ctx, `SELECT ifnull(sum(up), 0), ifnull(sum(down), 0) FROM hours WHERE monitor_id = ? AND hour >= ?`,
			id, now.Add(-span).Truncate(time.Hour).Unix()).Scan(&u.Up, &u.Down)
		if err != nil {
			return nil, time.Time{}, err
		}
		ups = append(ups, u)
	}
	return ups, time.UnixMilli(at), nil
}

// Outage is one outage of a site.
type Outage struct {
	Start   time.Time
	End     time.Time // Zero while it's still down.
	Removed bool      // It ended because the site was removed, not because it came back.
	Reason  probe.Reason
}

// Outages returns the newest n outages of a monitor, newest first.
func (d *DB) Outages(ctx context.Context, m scheduler.Monitor, n int) ([]Outage, error) {
	out, err := d.outages(ctx, m, n)
	if err != nil {
		return nil, fmt.Errorf("read outages of %s: %w", m.Name, err)
	}
	return out, nil
}

func (d *DB) outages(ctx context.Context, m scheduler.Monitor, n int) ([]Outage, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT started_at, ended_at, ifnull(ended_by, ''), reason FROM incidents
		WHERE monitor_id = (SELECT id FROM monitors WHERE name = ? AND target = ?) ORDER BY started_at DESC LIMIT ?`, m.Name, m.Target, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Outage
	for rows.Next() {
		var start int64
		var end sql.NullInt64
		var by string
		var o Outage
		if err := rows.Scan(&start, &end, &by, &o.Reason); err != nil {
			return nil, err
		}
		o.Start, o.Removed = time.UnixMilli(start), by == endRemoved
		if end.Valid {
			o.End = time.UnixMilli(end.Int64)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Group sums up the checks of a short stretch of time.
type Group struct {
	Answered int
	Down     int
	Latency  time.Duration // The average of the answered ones.
}

// Groups splits the time from start into n groups of the given size and sums
// up the checks in each.
func (d *DB) Groups(ctx context.Context, m scheduler.Monitor, start time.Time, size time.Duration, n int) ([]Group, error) {
	out := make([]Group, n)
	if err := d.groups(ctx, m, start, size, out); err != nil {
		return nil, fmt.Errorf("read checks of %s: %w", m.Name, err)
	}
	return out, nil
}

func (d *DB) groups(ctx context.Context, m scheduler.Monitor, start time.Time, size time.Duration, out []Group) error {
	rows, err := d.sql.QueryContext(ctx, `SELECT (at - ?3) / ?4,
			count(*) FILTER (WHERE status IN ('UP', 'DEGRADED')),
			count(*) FILTER (WHERE status = 'DOWN'),
			ifnull(avg(latency_us) FILTER (WHERE status IN ('UP', 'DEGRADED')), 0)
		FROM checks WHERE monitor_id = (SELECT id FROM monitors WHERE name = ?1 AND target = ?2) AND at >= ?3 AND at < ?3 + ?4 * ?5
		GROUP BY 1`, m.Name, m.Target, start.UnixMilli(), size.Milliseconds(), len(out))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var g Group
		var latency float64
		if err := rows.Scan(&i, &g.Answered, &g.Down, &latency); err != nil {
			return err
		}
		g.Latency = time.Duration(latency * float64(time.Microsecond))
		out[i] = g
	}
	return rows.Err()
}
