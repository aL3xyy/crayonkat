package status

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

// This file is the log of games on the Connection page. It says "session" and
// not "match": nobody can see from outside when a match starts.

type playedMonth struct {
	Name string
	Sum  string // "3 sessions, 5 h 12 min"
	Rows []playedRow
	More int // Left out of Rows.
}

type playedRow struct {
	ID, Game string
	Name     string // Of the server, or only the game if none was watched.
	When     string
	Going    bool

	Ping, Worst, Loss, Spikes string // "–" if nothing was measured.
	Level, WorstLevel         string
}

func (a *admin) playedMonths(ctx context.Context, measuring bool) []playedMonth {
	if a.history == nil {
		return nil
	}
	now := time.Now()
	return playedByMonth(a.played.get(ctx, now, a.history.NetGames), now, measuring)
}

// playedByMonth sorts sessions, newest first, into months of now's time zone.
func playedByMonth(list []connection.Session, now time.Time, measuring bool) []playedMonth {
	var months []playedMonth
	var count int
	var total time.Duration
	for _, s := range list {
		start := s.Start.In(now.Location())
		if name := start.Format("January 2006"); len(months) == 0 || months[len(months)-1].Name != name {
			months = append(months, playedMonth{Name: name})
			count, total = 0, 0
		}
		m := &months[len(months)-1]
		took := s.End.Sub(s.Start)
		count, total = count+1, total+took
		m.Sum = "1 session, " + minutes(total)
		if count > 1 {
			m.Sum = fmt.Sprintf("%d sessions, %s", count, minutes(total))
		}
		if len(m.Rows) == logRows {
			m.More++
			continue
		}
		m.Rows = append(m.Rows, toPlayedRow(s, start, now, measuring))
	}
	return months
}

func toPlayedRow(s connection.Session, start, now time.Time, measuring bool) playedRow {
	row := playedRow{ID: fmt.Sprint("play-", s.Start.Unix()), Game: s.Game, Name: s.Game, Going: s.State == connection.Going && measuring,
		Ping: "–", Worst: "–", Loss: "–", Spikes: "–"}
	if server, ok := servers.Known(s.Server); ok {
		row.Name = server.Name()
	}
	row.When = outageTime(start, now) + " · " + minutes(s.End.Sub(s.Start))
	if s.Link == ping.WiFi {
		row.When += " · WiFi" // On a cable there's nothing to explain.
	}
	if s.Measured == 0 {
		return row
	}
	row.Loss = lossText(s.Lost, s.Measured)
	if s.Average > 0 { // Something came back.
		row.Ping, row.Level = shortTime(s.Average), pingLevel(s.Average)
		row.Worst, row.WorstLevel = shortTime(s.Highest), pingLevel(s.Highest)
		row.Spikes = fmt.Sprint(s.Spikes)
	}
	return row
}

// lossText has a digit more than the boxes. Over hours, 0.3% are many pings,
// and "0%" would be wrong.
func lossText(lost, measured int) string {
	percent := 100 * float64(lost) / float64(measured)
	switch {
	case lost == 0:
		return "0%"
	case percent < 0.1:
		return "<0.1%"
	case percent < 9.95:
		return fmt.Sprintf("%.1f%%", percent)
	}
	return fmt.Sprintf("%.0f%%", percent)
}

// minutes is length without the seconds, they don't matter for a game.
func minutes(d time.Duration) string { return length(max(d.Round(time.Minute), time.Minute)) }

// PlayedSet is like OutageSet, for the games.
func (p connectionPage) PlayedSet() string {
	var b strings.Builder
	for _, m := range p.Played {
		fmt.Fprint(&b, m.Name, m.More)
		for _, r := range m.Rows {
			fmt.Fprint(&b, " ", r.ID, r.Name, r.Going) // The server can come later.
		}
	}
	return b.String()
}

// followGames turns noticing games on or off.
func (a *admin) followGames(w http.ResponseWriter, r *http.Request) {
	if err := a.connection.SetFollow(r.PostFormValue("on") == "1"); err != nil {
		slog.Error("save game setting", "err", err)
		http.Error(w, "Couldn't save the change: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/connection", http.StatusSeeOther)
}
