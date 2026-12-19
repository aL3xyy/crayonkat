package history

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
)

// row is a monitor's row in the file. Checks point to it instead of naming
// their site, so a check that was waiting during a rename still ends up in
// the right history.
type row struct {
	id      int64       // 0 until it's in the file. Only touched while saving.
	removed atomic.Bool // No longer in the list.
}

// rowChange says that a row now belongs to site: a new one, or one that was
// renamed.
type rowChange struct {
	row  *row
	site site
}

// saveChanges makes the changes in order, all or none. Doing them twice does
// no harm.
func (d *DB) saveChanges(ctx context.Context, changes []rowChange) error {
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

	// Kept apart until the commit worked, or a failed one would leave rows
	// with an id that isn't in the file.
	ids := make(map[*row]int64, len(changes))
	for _, c := range changes {
		id, ok := ids[c.row]
		if !ok {
			id = c.row.id
		}
		if id == 0 {
			err = add.QueryRowContext(ctx, c.site.name, c.site.target).Scan(&id)
		} else {
			err = rename(ctx, tx, id, c.site)
		}
		if err != nil {
			return err
		}
		ids[c.row] = id
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for r, id := range ids {
		r.id = id
	}
	return nil
}

// rename gives a row a new name. If a removed site still has history under
// that name, the renamed site's history replaces it.
func rename(ctx context.Context, tx *sql.Tx, id int64, to site) error {
	var old int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM monitors WHERE name = ? AND target = ? AND id != ?`, to.name, to.target, id).Scan(&old)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	default:
		// The monitor goes last, because the others refer to it.
		for _, q := range []string{
			`DELETE FROM checks WHERE monitor_id = ?`,
			`DELETE FROM hours WHERE monitor_id = ?`,
			`DELETE FROM incidents WHERE monitor_id = ?`,
			`DELETE FROM monitors WHERE id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, old); err != nil {
				return err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE monitors SET name = ? WHERE id = ?`, to.name, id)
	return err
}
