package history

import (
	"context"
	"database/sql"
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
