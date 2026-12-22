package history

import (
	"context"
	"database/sql"
	"time"
)

const (
	// Enough for the 24-hour chart, with a day to spare.
	keepChecksFor = 48 * time.Hour
	// The status page shows this many, and a monitor checked once a day needs
	// two months to get there. So they stay however old they are.
	keepChecks = 60
	// The page shows 30 days. Deleted history can't be rebuilt, so there's
	// plenty to spare.
	keepHoursFor = 90 * 24 * time.Hour

	// Nothing else is saved during a cleanup step, so each one stays small.
	cleanMonitors = 1000
	cleanRows     = 20_000
)

// clean deletes what's too old, for some of the monitors: those with an id
// above after. It returns where the next step goes on, 0 when that was the
// last one. listed has the ids of the monitors that are still being checked.
//
// SQLite reuses the space of deleted rows, so the file stops growing, but it
// doesn't get smaller.
func (d *DB) clean(ctx context.Context, now time.Time, listed map[int64]bool, after int64) (next int64, err error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() // Does nothing after Commit.
	if after == 0 {
		if err := cleanNetOutages(ctx, tx, now); err != nil {
			return 0, err
		}
		if err := cleanNetGames(ctx, tx, now); err != nil {
			return 0, err
		}
		if err := cleanNetMinutes(ctx, tx, now); err != nil {
			return 0, err
		}
	}
	ids, err := monitorIDs(ctx, tx, after)
	if err != nil {
		return 0, err
	}
	var deleted int64
	for i, id := range ids {
		n, err := cleanMonitor(ctx, tx, now, id, listed[id])
		if err != nil {
			return 0, err
		}
		deleted += n
		if deleted >= cleanRows || i == cleanMonitors-1 {
			next = id
			break
		}
	}
	return next, tx.Commit()
}

func monitorIDs(ctx context.Context, tx *sql.Tx, after int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM monitors WHERE id > ? ORDER BY id LIMIT ?`, after, cleanMonitors)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// cleanMonitor returns how many rows it deleted. A monitor that's no longer
// listed disappears completely once the last of its history is too old.
func cleanMonitor(ctx context.Context, tx *sql.Tx, now time.Time, id int64, listed bool) (int64, error) {
	keep := 0
	if listed {
		keep = keepChecks
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM checks WHERE monitor_id = ?1 AND at < ?2
		AND at NOT IN (SELECT at FROM checks WHERE monitor_id = ?1 ORDER BY at DESC LIMIT ?3)`,
		id, now.Add(-keepChecksFor).UnixMilli(), keep)
	if err != nil {
		return 0, err
	}
	checks, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	res, err = tx.ExecContext(ctx, `DELETE FROM hours WHERE monitor_id = ? AND hour < ?`, id, now.Add(-keepHoursFor).Unix())
	if err != nil {
		return 0, err
	}
	hours, err := res.RowsAffected()
	if err != nil || listed {
		return checks + hours, err
	}

	var left bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM checks WHERE monitor_id = ?1)
		OR EXISTS (SELECT 1 FROM hours WHERE monitor_id = ?1)`, id).Scan(&left)
	if err != nil || left {
		return checks + hours, err
	}
	return checks + hours, deleteMonitor(ctx, tx, id)
}

// deleteMonitor deletes a monitor with all of its history.
func deleteMonitor(ctx context.Context, tx *sql.Tx, id int64) error {
	// The monitor goes last, because the others refer to it.
	for _, q := range []string{
		`DELETE FROM checks WHERE monitor_id = ?`,
		`DELETE FROM hours WHERE monitor_id = ?`,
		`DELETE FROM incidents WHERE monitor_id = ?`,
		`DELETE FROM cert_warnings WHERE monitor_id = ?`,
		`DELETE FROM monitors WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}
