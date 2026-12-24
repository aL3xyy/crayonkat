package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/ping"
)

const (
	// KeepNetGames is how many games are kept. A new one replaces the oldest:
	// people look at the last few, and a longer list only gets in the way.
	KeepNetGames = 10
	// KeepDetours is how many games with a detour are kept, also after there
	// were KeepNetGames others.
	KeepDetours = 5
	// keepNetGamesFor is as long as for the outages.
	keepNetGamesFor = 366 * 24 * time.Hour
)

// NetGame saves the time a game was open, or what's new about it: the start
// says which one it is. It never waits for the disk.
func (w *Writer) NetGame(s connection.Session) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.changes = append(w.changes, netGame{s})
}

type netGame struct{ connection.Session }

func (c netGame) save(ctx context.Context, tx *changeTx) error {
	causes, err := json.Marshal(c.Causes)
	if err != nil {
		return err
	}
	detour := ""
	if c.Detour.Ping > 0 {
		data, err := json.Marshal(c.Detour)
		if err != nil {
			return err
		}
		detour = string(data)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO net_games
		(started_at, ended_at, state, game, server, link, sent, lost, avg_us, worst_us, jitter_us, spikes, causes, detour)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET ended_at = excluded.ended_at, state = excluded.state, game = excluded.game,
			server = excluded.server, link = excluded.link, sent = excluded.sent, lost = excluded.lost,
			avg_us = excluded.avg_us, worst_us = excluded.worst_us, jitter_us = excluded.jitter_us, spikes = excluded.spikes,
			causes = excluded.causes, detour = excluded.detour`,
		c.Start.Unix(), c.End.Unix(), netStates[c.State], c.Game, c.Server, string(c.Link), c.Measured, c.Lost,
		c.Average.Microseconds(), c.Highest.Microseconds(), c.Jitter.Microseconds(), c.Spikes, string(causes), detour)
	return err
}

func cleanNetGames(ctx context.Context, tx *sql.Tx, now time.Time) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM net_games WHERE ended_at < ?
		OR started_at NOT IN (SELECT started_at FROM net_games ORDER BY started_at DESC LIMIT ?)
		AND started_at NOT IN (SELECT started_at FROM net_games WHERE detour <> '' ORDER BY started_at DESC LIMIT ?)`,
		now.Add(-keepNetGamesFor).Unix(), KeepNetGames, KeepDetours)
	return err
}

// NetGames returns the last times a game was open that started after since,
// newest first. The lowest ping isn't saved.
func (d *DB) NetGames(ctx context.Context, since time.Time) ([]connection.Session, error) {
	out, err := d.netGames(ctx, since, "", KeepNetGames)
	if err != nil {
		return nil, fmt.Errorf("read games: %w", err)
	}
	return out, nil
}

// Detours returns the same, only for the games with a detour.
func (d *DB) Detours(ctx context.Context, since time.Time) ([]connection.Session, error) {
	out, err := d.netGames(ctx, since, "AND detour <> ''", KeepDetours)
	if err != nil {
		return nil, fmt.Errorf("read detours: %w", err)
	}
	return out, nil
}

func (d *DB) netGames(ctx context.Context, since time.Time, only string, most int) ([]connection.Session, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT started_at, ended_at, state, game, server, link, sent, lost, avg_us, worst_us, jitter_us, spikes, causes, detour
		FROM net_games WHERE started_at >= ? `+only+` ORDER BY started_at DESC LIMIT ?`, since.Unix(), most)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []connection.Session
	for rows.Next() {
		var s connection.Session
		var start, end, average, worst, jitter int64
		var state, link, causes, detour string
		if err := rows.Scan(&start, &end, &state, &s.Game, &s.Server, &link, &s.Measured, &s.Lost, &average, &worst, &jitter, &s.Spikes, &causes, &detour); err != nil {
			return nil, err
		}
		for _, c := range []struct {
			text string
			to   any
		}{{causes, &s.Causes}, {detour, &s.Detour}} {
			if c.text == "" {
				continue
			}
			if err := json.Unmarshal([]byte(c.text), c.to); err != nil {
				return nil, fmt.Errorf("causes or detour: %w", err)
			}
		}
		s.Start, s.End, s.State, s.Link = time.Unix(start, 0), time.Unix(end, 0), netState(state), ping.Link(link)
		s.Average, s.Highest, s.Jitter = time.Duration(average)*time.Microsecond, time.Duration(worst)*time.Microsecond, time.Duration(jitter)*time.Microsecond
		out = append(out, s)
	}
	return out, rows.Err()
}
