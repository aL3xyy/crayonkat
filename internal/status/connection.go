package status

import (
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/ping"
)

// connectionPage is what connection.html shows.
type connectionPage struct {
	Nav  nav
	On   bool
	Fail bool // It's on, but can't ping on this machine.
	// State is up, degraded, down or waiting, like for a monitor. It colors
	// the headline and picks the cat.
	State            string
	Cat              template.HTML
	Lead, Word, Tail string // The headline. Word gets the color.
	Note             string
	Hops             []hop
}

// hop is one box: the router, the internet or the game server.
type hop struct {
	ID, Name string
	Link     ping.Link // Only on the router.
	About    string
	State    string // Like above, "" if there's nothing to say.
	Word     string
	Measured bool // Without it there are no numbers.
	// Broken stops the pulse on the line before it.
	Broken             bool
	Ping, Jitter, Loss string
}

func (a *admin) connectionView() connectionPage {
	s := a.connection.Status()
	p := connectionPage{On: s.On, Fail: s.Err != nil, State: "waiting"}
	if !s.On || p.Fail {
		p.Cat = cats[moodOf[p.State]]
		return p
	}
	p.State = placeState(s.Verdict.State)
	p.Cat = cats[moodOf[p.State]]
	p.Lead, p.Word, p.Tail, p.Note = verdictText(s)
	router := toHop("router", "Your router", s.Router)
	router.Link = s.Link
	if s.Router.State == connection.None {
		router.About = "None on this network"
	}
	internet := toHop("internet", "Internet", s.Internet)
	internet.About = "Through your provider"
	p.Hops = []hop{router, internet}
	// Only a server the player added. Nobody should find one here that they
	// don't play on.
	if s.Game.State != connection.None {
		game := toHop("game", s.Game.Name, s.Game)
		game.About = "Valve's entry point"
		p.Hops = append(p.Hops, game)
	}
	return p
}

// verdictText says where the problem looks to be.
func verdictText(s connection.Status) (lead, word, tail, note string) {
	switch s.Verdict.Cause {
	case connection.Fine:
		return "Your connection is ", "good", "", inTime(s)
	case connection.NoConnection:
		return "This computer has ", "no network", "", "Check that WiFi is on, or that the cable is plugged in."
	case connection.Home:
		return "It looks like ", "your home network", "", "Even your own router has trouble answering. Try a cable, or move closer to it."
	case connection.HomeOrProvider:
		return "It looks like ", "your home or your provider", "", "Your router can't be measured, so it could be either of the two."
	case connection.Provider:
		return "It looks like ", "your provider", "", "Your router answers fine, the internet behind it doesn't. Another device using up the line looks the same."
	case connection.GameServer:
		return "It looks like ", "the way to " + s.Game.Name, "", "Your router and the internet are fine. Another server may be better right now."
	}
	if s.Internet.Err != nil {
		return "Can't measure right now", "", "", "That's a problem in CrayonKat, not in your connection. The reason is in its log."
	}
	return "Measuring your connection", "", "", "This takes a few seconds."
}

// inTime names the places that answer well. It's not always all of them: a
// router that's slow to answer pings doesn't make the connection bad.
func inTime(s connection.Status) string {
	var names []string
	if s.Router.State == connection.Good {
		names = append(names, "router")
	}
	if s.Internet.State == connection.Good {
		names = append(names, "internet")
	}
	if s.Game.State == connection.Good {
		names = append(names, s.Game.Name)
	}
	switch len(names) {
	case 0: // The headline is a few seconds behind the boxes.
		return "No trouble so far."
	case 1:
		if names[0] == "internet" {
			names[0] = "the internet"
		}
		return upperFirst(names[0]) + " answers in time."
	}
	last := len(names) - 1
	return upperFirst(strings.Join(names[:last], ", ")) + " and " + names[last] + " answer in time."
}

func upperFirst(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func toHop(id, name string, b connection.Box) hop {
	h := hop{ID: id, Name: name, State: placeState(b.State), Broken: b.State == connection.Bad || b.State == connection.Offline}
	switch b.State {
	case connection.None:
		h.State = ""
		return h
	case connection.Measuring:
		h.Word = "Measuring"
		if b.Err != nil {
			h.Word = "Can't ping"
		}
	case connection.Silent:
		h.Word = "Ignores pings"
		return h
	case connection.Offline:
		h.Word = "No network"
	case connection.Good:
		h.Word = "Good"
	case connection.Unstable:
		h.Word = "Unstable"
	case connection.Bad:
		h.Word = "Bad"
	}
	n := b.Numbers
	if n.Measured == 0 {
		return h
	}
	h.Measured = true
	h.Ping, h.Jitter = "–", "–"
	if n.Average > 0 { // Something came back.
		h.Ping, h.Jitter = shortTime(n.Average), shortTime(n.Jitter)
	}
	h.Loss = fmt.Sprintf("%.0f%%", 100*float64(n.Lost)/float64(n.Measured))
	return h
}

// shortTime is a ping for a box. Under 10 ms a whole number is too coarse:
// a router takes 1.
func shortTime(d time.Duration) string {
	ms := float64(d) / float64(time.Millisecond)
	if ms < 9.95 {
		return fmt.Sprintf("%.1f ms", ms)
	}
	return fmt.Sprintf("%.0f ms", ms)
}

func placeState(s connection.State) string {
	switch s {
	case connection.Good:
		return "up"
	case connection.Unstable:
		return "degraded"
	case connection.Bad, connection.Offline:
		return "down"
	}
	return "waiting"
}

func (a *admin) connectionPage(w http.ResponseWriter, r *http.Request) {
	p := a.connectionView()
	p.Nav = a.nav(r, "connection")
	render(w, "connection", p, http.StatusOK)
}

// connectionLive is only the part that changes. An open page asks for it
// every second.
func (a *admin) connectionLive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	render(w, "connection-live", a.connectionView(), http.StatusOK)
}

func (a *admin) switchConnection(w http.ResponseWriter, r *http.Request) {
	if err := a.connection.SetOn(r.PostFormValue("on") == "1"); err != nil {
		slog.Error("save connection setting", "err", err)
		http.Error(w, "couldn't save the change: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/connection", http.StatusSeeOther)
}
