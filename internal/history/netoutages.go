package history

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

// keepNetOutages is long, because someone may want to show their provider a
// whole year. There are few of them.
const keepNetOutages = 366 * 24 * time.Hour

// How they're written in the file. Never change one, old files have them.
var (
	netStates = map[connection.OutageState]string{connection.Going: "going", connection.Over: "over", connection.Unseen: "unseen"}
	netCauses = map[connection.Cause]string{connection.Provider: "provider", connection.Home: "home",
		connection.HomeOrProvider: "home or provider", connection.NoConnection: "pc"}
)

// NetOutage saves a time without internet, or what's new about one: the start
// says which one it is. It never waits for the disk.
func (w *Writer) NetOutage(o connection.Outage) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.changes = append(w.changes, netOutage{o})
}

type netOutage struct{ connection.Outage }

func (c netOutage) save(ctx context.Context, tx *changeTx) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO net_outages (started_at, ended_at, state, cause) VALUES (?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET ended_at = excluded.ended_at, state = excluded.state, cause = excluded.cause`,
		c.Start.Unix(), c.End.Unix(), netStates[c.State], netCauses[c.Cause])
	return err
}

// netLeftOpen is for the start: what was still going when the last run ended
// has an end nobody saw.
type netLeftOpen struct{}

func (netLeftOpen) save(ctx context.Context, tx *changeTx) error {
	_, err := tx.ExecContext(ctx, `UPDATE net_outages SET state = 'unseen' WHERE state = 'going'`)
	if err == nil {
		_, err = tx.ExecContext(ctx, `UPDATE net_games SET state = 'unseen' WHERE state = 'going'`)
	}
	return err
}

// netState reads a state from the file. One this version doesn't know has an
// end nobody saw, that's never wrong.
func netState(text string) connection.OutageState {
	for s, t := range netStates {
		if t == text {
			return s
		}
	}
	return connection.Unseen
}

func cleanNetOutages(ctx context.Context, tx *sql.Tx, now time.Time) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM net_outages WHERE ended_at < ?`, now.Add(-keepNetOutages).Unix())
	return err
}

// NetOutages returns the times without internet that started after since,
// newest first.
func (d *DB) NetOutages(ctx context.Context, since time.Time) ([]connection.Outage, error) {
	out, err := d.netOutages(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("read internet outages: %w", err)
	}
	return out, nil
}

func (d *DB) netOutages(ctx context.Context, since time.Time) ([]connection.Outage, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT started_at, ended_at, state, cause FROM net_outages
		WHERE started_at >= ? ORDER BY started_at DESC`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []connection.Outage
	for rows.Next() {
		var start, end int64
		var state, cause string
		if err := rows.Scan(&start, &end, &state, &cause); err != nil {
			return nil, err
		}
		o := connection.Outage{Start: time.Unix(start, 0), End: time.Unix(end, 0), State: netState(state), Cause: connection.HomeOrProvider}
		for c, text := range netCauses {
			if text == cause {
				o.Cause = c
			}
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
