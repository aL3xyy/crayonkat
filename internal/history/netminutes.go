package history

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

const (
	// The seconds are for looking closely at something that just happened.
	keepNetPings = 7 * 24 * time.Hour
	keepNetSums  = 90 * 24 * time.Hour
	// maxChanges is how many changes can wait for a disk that doesn't work.
	// Minutes are left out from there on, there's one more every minute.
	maxChanges = 1000
)

// NetMinute saves a minute of pings. It never waits for the disk.
func (w *Writer) NetMinute(m connection.Minute) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.changes) >= maxChanges {
		w.full.Add(1)
		return
	}
	w.changes = append(w.changes, netMinute{m})
}

type netMinute struct{ connection.Minute }

func (c netMinute) save(ctx context.Context, tx *changeTx) error {
	for name, pings := range c.Pings {
		if err := saveNetMinute(ctx, tx.Tx, name, c.Start, pings); err != nil {
			return err
		}
	}
	return nil
}

func saveNetMinute(ctx context.Context, tx *sql.Tx, name string, minute int64, pings []connection.Ping) error {
	var id int64
	// The update changes nothing, see saveChanges.
	err := tx.QueryRowContext(ctx, `INSERT INTO net_places (name) VALUES (?)
		ON CONFLICT DO UPDATE SET name = name RETURNING id`, name).Scan(&id)
	if err != nil {
		return err
	}
	// Stopped and started again within a minute: the first part is there.
	var before []byte
	err = tx.QueryRowContext(ctx, `SELECT pings FROM net_seconds WHERE place_id = ? AND minute = ?`, id, minute).Scan(&before)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	whole := make([]connection.Ping, connection.PerMinute)
	copy(whole, pings)
	for i := range whole {
		if whole[i] == connection.NotMeasured && len(before) >= 2*i+2 {
			whole[i] = connection.Ping(binary.LittleEndian.Uint16(before[2*i:]))
		}
	}
	packed := make([]byte, 0, 2*len(whole))
	for _, p := range whole {
		packed = binary.LittleEndian.AppendUint16(packed, uint16(p))
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO net_seconds (place_id, minute, pings) VALUES (?, ?, ?)
		ON CONFLICT DO UPDATE SET pings = excluded.pings`, id, minute, packed); err != nil {
		return err
	}
	n := connection.Sum(whole)
	us := func(d time.Duration) sql.NullInt64 {
		return sql.NullInt64{Int64: d.Microseconds(), Valid: n.Lost < n.Measured}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO net_minutes (place_id, minute, sent, lost, avg_us, worst_us, jitter_us) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET sent = excluded.sent, lost = excluded.lost, avg_us = excluded.avg_us, worst_us = excluded.worst_us, jitter_us = excluded.jitter_us`,
		id, minute, n.Measured, n.Lost, us(n.Average), us(n.Highest), us(n.Jitter))
	return err
}

func cleanNetMinutes(ctx context.Context, tx *sql.Tx, now time.Time) error {
	// By place, because that's what the rows are sorted by.
	for _, q := range []struct {
		sql  string
		keep time.Duration
	}{
		{`DELETE FROM net_seconds WHERE place_id IN (SELECT id FROM net_places) AND minute < ?`, keepNetPings},
		{`DELETE FROM net_minutes WHERE place_id IN (SELECT id FROM net_places) AND minute < ?`, keepNetSums},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, now.Add(-q.keep).Unix()); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM net_places WHERE NOT EXISTS (SELECT 1 FROM net_minutes WHERE place_id = id)
		AND NOT EXISTS (SELECT 1 FROM net_seconds WHERE place_id = id)`)
	return err
}

// NetPart is a part of the time a place was measured, a few minutes or hours.
type NetPart struct {
	Start          time.Time
	Sent, Lost     int
	Average, Worst time.Duration // 0 if nothing came back.
	Best           time.Duration // The minute with the lowest average. Single pings aren't in the sums.
}

// NetParts returns how a place did since a time, in parts of the given
// length, oldest first. Parts without a ping are left out. They start at full
// multiples of step in UTC.
func (d *DB) NetParts(ctx context.Context, name string, since time.Time, step time.Duration) ([]NetPart, error) {
	parts, err := d.netParts(ctx, name, since, step)
	if err != nil {
		return nil, fmt.Errorf("read pings of %s: %w", name, err)
	}
	return parts, nil
}

func (d *DB) netParts(ctx context.Context, name string, since time.Time, step time.Duration) ([]NetPart, error) {
	// A minute with more answers counts more, or one where a single ping came
	// back would weigh as much as a full one.
	rows, err := d.sql.QueryContext(ctx, `SELECT minute / ?1 * ?1 AS part, sum(sent), sum(lost),
			ifnull(sum(avg_us * (sent - lost)) / nullif(sum(sent - lost), 0), 0), ifnull(max(worst_us), 0), ifnull(min(avg_us), 0)
		FROM net_minutes WHERE place_id = (SELECT id FROM net_places WHERE name = ?2) AND minute >= ?3
		GROUP BY part ORDER BY part`, int64(step/time.Second), name, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var parts []NetPart
	for rows.Next() {
		var start, average, worst, best int64
		var p NetPart
		if err := rows.Scan(&start, &p.Sent, &p.Lost, &average, &worst, &best); err != nil {
			return nil, err
		}
		p.Start = time.Unix(start, 0)
		p.Average, p.Worst, p.Best = time.Duration(average)*time.Microsecond, time.Duration(worst)*time.Microsecond, time.Duration(best)*time.Microsecond
		parts = append(parts, p)
	}
	return parts, rows.Err()
}
