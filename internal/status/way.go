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

// This file is the card about the way to the picked game server.

type wayCard struct {
	ID, Game, Name string
	Checked        string // "today, 3:04 PM", empty before the first check.
	Lead           string
	State          string // Of the lead: up, degraded or empty.
	Note           string
	Help           string   // What to do about it, empty if there's nothing.
	Bars           []wayBar // Both pings side by side, empty if there's only one.
	Rows           []wayRow
	Tunnel         bool   // The route goes through a VPN.
	Copy           string // The whole thing as text, for the provider.
	Send           bool   // The provider should get it.
	Set            string // Changes with every check and every other server.
}

type wayBar struct {
	Name, About string
	Ping        string
	Share       int // Its length, in % of the longer one.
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
	c := &wayCard{ID: server.ID, Game: server.Game, Name: server.Name(), Tunnel: s.Tunnel, Set: server.ID}
	if way.Checked.IsZero() {
		c.Lead = "Not checked yet"
		c.Note = "The check compares your ping to this server with other servers in " + server.City + ". It takes about 10 seconds."
		return c
	}
	at := way.Checked.In(now.Location())
	c.Checked = strings.NewReplacer("Today", "today", "Yesterday", "yesterday").Replace(outageTime(at, now))
	c.Set += fmt.Sprint(" ", at.UnixNano(), c.Checked) // It says "today", and that changes at midnight.
	c.Rows = wayRows(way, s.Tunnel)
	switch {
	case way.Ping == 0:
		c.Lead = "The server did not respond"
		c.Note = "The route can't be compared right now. Please try again in a few minutes."
		if len(c.Rows) > 0 {
			c.Note += " The full route below shows how far your traffic got."
		}
	case way.NearPing == 0:
		c.Lead = "No comparison available"
		c.Note = "CrayonKat found no other server in " + server.City + " to compare with, so it can't tell whether a faster route exists. This doesn't mean there is a problem."
	case way.Detour():
		c.Lead, c.State = "Your route takes a detour", "degraded"
		c.Note = fmt.Sprintf("Another server in %s responds %s faster. Both are in the same city, so your ping could be lower.", server.City, shortTime(way.Ping-way.NearPing))
		c.Help = "Your provider usually chooses the route. You can send them these results and ask them to check it."
		c.Send = !s.Tunnel
		if s.Tunnel {
			c.Help = "Your traffic goes through a VPN or a traffic mode from the DNS page, which has its own route. Turn it off and check again to compare."
		}
	case way.Ping < way.NearPing:
		c.Lead, c.State = "No detour found", "up"
		c.Note = server.Name() + " responds faster than the other server in " + server.City + ", so nothing suggests that your traffic takes a longer path."
	default:
		c.Lead, c.State = "No detour found", "up"
		c.Note = "The difference between the two servers is within the normal range, so your traffic most likely takes a normal route."
	}
	if way.Ping > 0 && way.NearPing > 0 {
		longest := max(way.Ping, way.NearPing)
		bar := func(name, about string, ping time.Duration) wayBar {
			return wayBar{name, about, shortTime(ping), int(ping * 100 / longest)}
		}
		about := "Your game server"
		if server.StandIn {
			about = "Stands in for the game server"
		}
		c.Bars = []wayBar{
			bar(server.Name(), about, way.Ping),
			bar("Another server in "+server.City, "Run by "+way.Near.Owner(), way.NearPing),
		}
	}
	c.Copy = wayText(way, c.Rows, s.Tunnel, at)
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
