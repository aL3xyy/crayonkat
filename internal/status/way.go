package status

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

// This file is the result of the last check of the way to the picked game
// server. The map shows it, see map.go.

type wayCard struct {
	Checked string // "today, 3:04 PM", empty before the first check.
	Lead    string
	State   string // Of the lead: up, degraded or empty.
	Copy    string // The whole thing as text, for the provider.
	Send    bool   // The provider should get it.
	Set     string // Changes with every check and every other server.
}

type wayRow struct {
	Step    string // "3", or "8 to 10" for silent ones in a row.
	Where   string // Whose it is, empty if it didn't answer.
	Address string
	Ping    string
}

const (
	whereRouter = "Your router"
	whereLocal  = "Local network"
	whereVPN    = "VPN"
	noResponse  = "No response"
)

func toWayCard(s connection.Status, now time.Time) *wayCard {
	server, way := s.Game.Server, s.Way
	if server.ID == "" {
		return nil
	}
	c := &wayCard{Set: server.ID}
	if way.Checked.IsZero() {
		c.Lead = "Not checked yet"
		return c
	}
	at := way.Checked.In(now.Location())
	c.Checked = strings.NewReplacer("Today", "today", "Yesterday", "yesterday").Replace(outageTime(at, now))
	c.Set += fmt.Sprint(" ", at.UnixNano(), c.Checked) // It says "today", and that changes at midnight.
	switch {
	case way.Ping == 0:
		c.Lead = "The server did not respond"
	case way.NearPing == 0:
		c.Lead = "No comparison available"
	case way.Detour():
		c.Lead, c.State = "Your route takes a detour", "degraded"
		c.Send = !s.Tunnel // The provider can't change the route of a VPN.
	default:
		c.Lead, c.State = "No detour found", "up"
	}
	c.Copy = wayText(way, wayRows(way, s.Tunnel), s.Tunnel, at)
	return c
}

func wayRows(way connection.Way, tunnel bool) []wayRow {
	var rows []wayRow
	for i := 0; i < len(way.Routers); i++ {
		r := way.Routers[i]
		if r.Address.IsValid() {
			rows = append(rows, wayRow{fmt.Sprint(i + 1), wayWhere(i, r.Address, tunnel), r.Address.String(), shortTime(r.Ping)})
			continue
		}
		first := i
		for i+1 < len(way.Routers) && !way.Routers[i+1].Address.IsValid() {
			i++
		}
		row := wayRow{Step: fmt.Sprint(first + 1)}
		if i > first {
			row.Step = fmt.Sprintf("%d to %d", first+1, i+1)
		}
		rows = append(rows, row)
	}
	if way.Arrived {
		rows = append(rows, wayRow{fmt.Sprint(len(way.Routers) + 1), way.Server.Name(), way.Address.String(), shortTime(way.Ping)})
	}
	return rows
}

var homes = netip.MustParsePrefix("192.168.0.0/16")

// wayWhere says whose router the one at index i probably is. An address only
// tells so much: 192.168 right after the first router is mostly a second one
// at home. Any other private one is mostly the provider's, and some providers
// use 192.168 inside their network too.
func wayWhere(i int, addr netip.Addr, tunnel bool) string {
	switch {
	case tunnel && (i == 0 || connection.Inside(addr)):
		return whereVPN
	case i == 0:
		return whereRouter
	case i == 1 && homes.Contains(addr):
		return whereLocal
	case connection.Inside(addr):
		return "Your provider"
	}
	return "Internet"
}

// sent is what the text for the provider says about a step. The addresses at
// home stay out of it.
func (r wayRow) sent() string {
	switch r.Where {
	case whereRouter, whereLocal, whereVPN:
		return r.Where
	}
	return r.Address
}

// wayText is for a message to the provider.
func wayText(way connection.Way, rows []wayRow, tunnel bool, at time.Time) string {
	var b strings.Builder
	if way.Detour() {
		through := ""
		if tunnel {
			through = " through a VPN"
		}
		fmt.Fprintf(&b, "My traffic to %s%s appears to take a longer route than necessary.\n\n", way.Server.City, through)
	}
	line := func(address, what string, ping time.Duration) {
		answer := noResponse
		if ping > 0 {
			answer = shortTime(ping)
		}
		fmt.Fprintf(&b, "%s: %s (%s)\n", address, answer, what)
	}
	line(way.Address.String(), "server in "+way.Server.City, way.Ping)
	if way.NearPing > 0 {
		line(way.NearAddress.String(), "another server in "+way.Near.City, way.NearPing)
	}
	if way.Detour() && !tunnel { // It isn't the provider's route then.
		fmt.Fprintf(&b, "\nTwo servers in the same city should have a similar ping. Could you please check the routing to %s?\n", way.Address)
	}
	fmt.Fprintf(&b, "\nRoute to %s:\n", way.Address)
	for _, r := range rows {
		if r.Where == "" {
			fmt.Fprintf(&b, "%s  %s\n", r.Step, noResponse)
			continue
		}
		fmt.Fprintf(&b, "%s  %s  %s\n", r.Step, r.sent(), r.Ping)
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
	itself := r.PostFormValue("auto") == "1" // The page started it, not a click.
	err := a.connection.CheckWay(ctx, r.PostFormValue("id"), !itself)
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
		a.lookUpRouters(a.connection.Status().Way, !itself) // The page doesn't wait for it.
		http.Redirect(w, r, "/admin/connection", http.StatusSeeOther)
	}
}
