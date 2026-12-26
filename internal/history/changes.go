package history

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"time"

	"github.com/aL3xyy/crayonkat/internal/outage"
	"github.com/aL3xyy/crayonkat/internal/probe"
)

// row is a monitor's row in the file. Checks point to it instead of naming
// their site, so a check that was waiting during a rename still ends up in
// the right history.
type row struct {
	id      int64        // 0 until it's in the file. Only touched while saving.
	removed atomic.Bool  // No longer in the list.
	outage  outage.State // Guarded by Writer.mu.
	certs   certs        // Guarded by Writer.mu.
}

// change is something that must not get lost: losing a rename would cost a
// site its history, and losing the end of an outage would make it go on
// forever. Changes are saved in order and tried again until that works, so
// saving one twice has to do no harm.
type change interface {
	save(ctx context.Context, tx *changeTx) error
}

// changeTx is one round of saving changes.
type changeTx struct {
	*sql.Tx
	// Rows that got their id in this round. Kept apart until the commit
	// worked, or a failed one would leave rows with an id that isn't in the
	// file.
	ids map[*row]int64
	add *sql.Stmt // Adds a monitor, or finds the one that's there.
}

func (tx *changeTx) id(r *row) int64 {
	if id, ok := tx.ids[r]; ok {
		return id
	}
	return r.id
}

// saveChanges saves all the changes or none.
func (d *DB) saveChanges(ctx context.Context, changes []change) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // Does nothing after Commit.
	// The update changes nothing, but without one SQLite returns no id for a
	// row that's already there.
	add, err := tx.PrepareContext(ctx, `INSERT INTO monitors (name, target) VALUES (?, ?)
		ON CONFLICT DO UPDATE SET name = name RETURNING id`)
	if err != nil {
		return err
	}
	defer add.Close()

	round := &changeTx{Tx: tx, ids: make(map[*row]int64), add: add}
	for _, c := range changes {
		if err := c.save(ctx, round); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for r, id := range round.ids {
		r.id = id
	}
	return nil
}

// siteChanged says that a row now belongs to site: a new one, or one that was
// renamed.
type siteChanged struct {
	row  *row
	site site
}

func (c siteChanged) save(ctx context.Context, tx *changeTx) error {
	if id := tx.id(c.row); id != 0 {
		return rename(ctx, tx.Tx, id, c.site)
	}
	var id int64
	if err := tx.add.QueryRowContext(ctx, c.site.name, c.site.target).Scan(&id); err != nil {
		return err
	}
	tx.ids[c.row] = id
	return nil
}

// rename gives a row a new name. If a removed site still has history under
// that name, the renamed site's history replaces it.
func rename(ctx context.Context, tx *sql.Tx, id int64, to site) error {
	var old int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM monitors WHERE name = ? AND target = ? AND id != ?`, to.name, to.target, id).Scan(&old)
	if err == nil {
		err = deleteMonitor(ctx, tx, old)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE monitors SET name = ? WHERE id = ?`, to.name, id)
	return err
}

// outageStarted adds an outage that's still going on.
type outageStarted struct {
	row    *row
	outage outage.State
}

func (c outageStarted) save(ctx context.Context, tx *changeTx) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO incidents (monitor_id, started_at, reason) SELECT ?1, ?2, ?3
		WHERE NOT EXISTS (SELECT 1 FROM incidents WHERE monitor_id = ?1 AND started_at = ?2)`,
		tx.id(c.row), c.outage.Since.UnixMilli(), string(c.outage.Reason))
	return err
}

// How an outage ended.
const (
	endRecovered = "recovered"
	endRemoved   = "removed" // Nobody knows if the site came back.
)

// outageEnded closes a row's open outage.
type outageEnded struct {
	row *row
	at  time.Time
	by  string
}

func (c outageEnded) save(ctx context.Context, tx *changeTx) error {
	_, err := tx.ExecContext(ctx, `UPDATE incidents SET ended_at = ?, ended_by = ? WHERE monitor_id = ? AND ended_at IS NULL`,
		c.at.UnixMilli(), c.by, tx.id(c.row))
	return err
}

// states returns how each monitor was doing when the last run stopped, by
// monitor id: an outage that's still open, or a failed last check. Monitors
// that were fine are left out, and so are those whose last check had no
// internet. That the count already started over once isn't remembered: it can do
// that once more then, which is at worst a late outage and never a false one.
func (d *DB) states(ctx context.Context) (map[int64]outage.State, error) {
	states := make(map[int64]outage.State)
	read := func(query string, state func(at time.Time, reason probe.Reason) outage.State) error {
		rows, err := d.sql.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, at int64
			var reason probe.Reason
			if err := rows.Scan(&id, &at, &reason); err != nil {
				return err
			}
			states[id] = state(time.UnixMilli(at), reason)
		}
		return rows.Err()
	}

	err := read(`SELECT m.id, c.at, c.reason FROM monitors m JOIN checks c ON c.monitor_id = m.id
		AND c.at = (SELECT at FROM checks WHERE monitor_id = m.id AND (status != 'UNKNOWN' OR reason = 'NO_INTERNET') ORDER BY at DESC LIMIT 1)
		WHERE c.status = 'DOWN'`,
		func(at time.Time, reason probe.Reason) outage.State {
			s, _ := outage.State{}.Next(probe.StatusDown, reason, at)
			return s
		})
	if err != nil {
		return nil, err
	}
	// Second, because an open outage says more than its last check.
	if err := read(`SELECT monitor_id, started_at, reason FROM incidents WHERE ended_at IS NULL`, outage.Open); err != nil {
		return nil, err
	}
	return states, nil
}
