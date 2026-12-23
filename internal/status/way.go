package status

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

// This file is the card about the way to the picked game server.

type wayCard struct {
	ID, Name string
	Checked  string // "Today, 3:04 PM", empty before the first check.
	Lead     string
	State    string // Of the lead: up, degraded or empty.
	Note     string
	Rows     []wayRow
	Copy     string // The whole thing as text, for the provider.
	Set      string // Changes with every check and every other server.
}

type wayRow struct {
	Number string // "3", or "8 to 10" for silent ones in a row.
	What   string // Empty if it didn't answer.
	Ping   string
}

func toWayCard(s connection.Status, now time.Time) *wayCard {
	server, way := s.Game.Server, s.Way
	if server.ID == "" {
		return nil
	}
	c := &wayCard{ID: server.ID, Name: server.Name(), Set: server.ID}
	if way.Checked.IsZero() {
		c.Lead = "Not checked yet"
		c.Note = "Compares your ping with other servers in " + server.City + " and shows the route. This takes about 10 seconds."
		return c
	}
	at := way.Checked.In(now.Location())
	c.Checked = strings.NewReplacer("Today", "today", "Yesterday", "yesterday").Replace(outageTime(at, now))
	c.Set += fmt.Sprint(" ", at.UnixNano(), c.Checked) // It says "today", and that changes at midnight.
	switch {
	case way.Ping == 0:
		c.Lead, c.Note = "No answer", server.Name()+" didn't answer. You can still see how far your traffic got."
	case way.Detour():
		c.Lead, c.State = "Your traffic takes a detour", "degraded"
		c.Note = fmt.Sprintf("Your ping is %s, but only %s to another server in %s. Your provider usually chooses the route, so send them this result.", shortTime(way.Ping), shortTime(way.NearPing), server.City)
	case way.NearPing == 0:
		c.Lead, c.Note = "Nothing to compare with", "No other server in "+server.City+" answered, so CrayonKat can't tell if there's a shorter route."
	default:
		c.Lead, c.State = "No detour", "up"
		c.Note = fmt.Sprintf("Your ping is %s, and %s to another server in %s.", shortTime(way.Ping), shortTime(way.NearPing), server.City)
	}
	c.Rows = wayRows(way)
	c.Copy = wayText(way, c.Rows, at)
	return c
}

func wayRows(way connection.Way) []wayRow {
	var rows []wayRow
	for i := 0; i < len(way.Routers); i++ {
		r := way.Routers[i]
		if r.Address.IsValid() {
			row := wayRow{Number: fmt.Sprint(i + 1), What: r.Address.String(), Ping: shortTime(r.Ping)}
			if i == 0 {
				row.What = "Your router"
			}
			rows = append(rows, row)
			continue
		}
		first := i
		for i+1 < len(way.Routers) && !way.Routers[i+1].Address.IsValid() {
			i++
		}
		row := wayRow{Number: fmt.Sprint(first + 1)}
		if i > first {
			row.Number = fmt.Sprintf("%d to %d", first+1, i+1)
		}
		rows = append(rows, row)
	}
	if way.Arrived {
		rows = append(rows, wayRow{Number: fmt.Sprint(len(way.Routers) + 1), What: way.Server.Name(), Ping: shortTime(way.Ping)})
	}
	return rows
}

// wayText is for a message to the provider. The address of the router at home
// stays out of it.
func wayText(way connection.Way, rows []wayRow, at time.Time) string {
	var b strings.Builder
	if way.Detour() {
		fmt.Fprintf(&b, "My traffic to %s takes a detour.\n\n", way.Server.City)
	}
	line := func(address, what string, ping time.Duration) {
		answer := "no answer"
		if ping > 0 {
			answer = shortTime(ping)
		}
		fmt.Fprintf(&b, "%s: %s (%s)\n", address, answer, what)
	}
	line(way.Address.String(), "server in "+way.Server.City, way.Ping)
	if way.NearPing > 0 {
		line(way.NearAddress.String(), "another server in "+way.Near.City, way.NearPing)
	}
	fmt.Fprintf(&b, "\nRoute to %s:\n", way.Address)
	for _, r := range rows {
		if r.What == "" {
			fmt.Fprintf(&b, "%s  no answer\n", r.Number)
			continue
		}
		fmt.Fprintf(&b, "%s  %s  %s\n", r.Number, r.What, r.Ping)
	}
	fmt.Fprintf(&b, "\nMeasured %s with CrayonKat", at.Format("Jan 2, 2006, 3:04 PM (UTC-07:00)"))
	return b.String()
}

// checkWay checks the way to a server. The page shows the result by itself.
func (a *admin) checkWay(w http.ResponseWriter, r *http.Request) {
	// Longer than the server normally waits (WriteTimeout in cmd/crayonkat).
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(32 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		slog.Warn("more time for the way", "err", err)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 28*time.Second)
	defer cancel()
	err := a.connection.CheckWay(ctx, r.PostFormValue("id"))
	switch {
	case r.Context().Err() != nil:
		return
	case errors.Is(err, connection.ErrBusy):
		http.Error(w, "Another test is running. Try again in a few seconds.", http.StatusConflict)
	case errors.Is(err, connection.ErrNotWatched):
		http.Error(w, "The network or the list of servers just changed. Try again.", http.StatusConflict)
	case err != nil:
		slog.Error("check the way to a game server", "err", err)
		http.Error(w, "Something went wrong. Details are in CrayonKat's log.", http.StatusInternalServerError)
	default:
		http.Redirect(w, r, "/admin/connection", http.StatusSeeOther)
	}
}
