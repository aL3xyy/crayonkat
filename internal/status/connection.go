package status

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/servers"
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
	Servers          []serverRow
	Games            []gameServers // To add one from.
}

// serverRow is a game server in the list.
type serverRow struct {
	hop
	Picked bool
	Bars   []pingBar // The last minute.
}

// pingBar is one second. Height is in percent, 0 if it wasn't measured.
type pingBar struct {
	Height int
	Lost   bool
	Slow   bool
}

// gameServers are all servers of one game.
type gameServers struct {
	Game    string
	Servers []servers.Server
}

// Set says which boxes and rows there are. When it changes, the page puts in
// all of them again instead of only the numbers.
func (p connectionPage) Set() string {
	var ids []string
	for _, s := range p.Servers {
		id := s.ID
		if s.Picked {
			id += "*"
		}
		ids = append(ids, id)
	}
	return strings.Join(ids, " ")
}

// hop is one box: the router, the internet or the game server.
type hop struct {
	ID, Name string
	Link     ping.Link // Only on the router.
	Game     string    // Only on game servers.
	About    string
	State    string // Like above, "" if there's nothing to say.
	Word     string
	Measured bool // Without it there are no numbers.
	// Broken stops the pulse on the line before it.
	Broken             bool
	Ping, Jitter, Loss string
	Level              string // Of the ping: up, degraded or down, for its color.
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
		game := toHop("game", s.Game.Server.Name(), s.Game)
		game.About, game.Game = s.Game.Server.Note(), s.Game.Server.Game
		p.Hops = append(p.Hops, game)
	}
	for _, b := range s.Servers {
		row := serverRow{hop: toHop(b.Server.ID, b.Server.Name(), b), Picked: b.Picked, Bars: pingBars(b.Minute, b.Numbers.Average)}
		row.About, row.Game = b.Server.Note(), b.Server.Game
		p.Servers = append(p.Servers, row)
	}
	return p
}

// pingBars draws a minute of pings. A steady line stays low, so a spike has
// room to stand out.
func pingBars(pings []connection.Ping, average time.Duration) []pingBar {
	top, lowest := average*5/2, time.Duration(0)
	for _, p := range pings {
		if rtt, ok := p.RTT(); ok {
			top = max(top, rtt)
			if lowest == 0 || rtt < lowest {
				lowest = rtt
			}
		}
	}
	bars := make([]pingBar, len(pings))
	for i, p := range pings {
		if rtt, ok := p.RTT(); ok {
			// Under 8% there's nothing to see.
			bars[i] = pingBar{Height: max(int(100*rtt/top), 8), Slow: rtt >= lowest+slowerBy}
		} else if p != connection.NotMeasured {
			bars[i] = pingBar{Height: 100, Lost: true}
		}
	}
	return bars
}

// slowerBy is how far over the best ping of the minute a bar turns yellow.
const slowerBy = 50 * time.Millisecond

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
		return "It looks like ", "the way to " + s.Game.Server.Name(), "", "Your router and the internet are fine. Another server may be better right now."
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
		names = append(names, s.Game.Server.Name())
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
		h.Level = pingLevel(n.Average)
	}
	h.Loss = fmt.Sprintf("%.0f%%", 100*float64(n.Lost)/float64(n.Measured))
	return h
}

// pingLevel is how good a ping is to play with. It's not the state: a server
// far away can be steady and still be slow. It goes by the number on the page.
func pingLevel(d time.Duration) string {
	d = d.Round(time.Millisecond)
	switch {
	case d < connection.SmoothUnder:
		return "up"
	case d < connection.PlayableUnder:
		return "degraded"
	}
	return "down"
}

// Smooth and Playable are the same limits in ms, for the picker's script.
func (connectionPage) Smooth() int64   { return connection.SmoothUnder.Milliseconds() }
func (connectionPage) Playable() int64 { return connection.PlayableUnder.Milliseconds() }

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
	if p.On && a.servers != nil {
		for _, s := range a.servers.List() {
			if n := len(p.Games); n == 0 || p.Games[n-1].Game != s.Game {
				p.Games = append(p.Games, gameServers{Game: s.Game})
			}
			g := &p.Games[len(p.Games)-1]
			g.Servers = append(g.Servers, s)
		}
	}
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

// changeServers adds, removes or picks a game server.
func (a *admin) changeServers(w http.ResponseWriter, r *http.Request) {
	var err error
	switch id := r.PostFormValue("id"); r.PostFormValue("do") {
	case "add":
		if err = a.connection.Add(id); errors.Is(err, connection.ErrNoAddress) && a.servers != nil {
			// Not looked up yet, like right after the first start.
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if refreshErr := a.servers.Refresh(ctx); refreshErr != nil {
				slog.Warn("look up game servers", "err", refreshErr)
			}
			err = a.connection.Add(id)
		}
	case "remove":
		err = a.connection.Remove(id)
	case "pick":
		err = a.connection.Pick(id)
	default:
		http.Error(w, "add, remove or pick?", http.StatusBadRequest)
		return
	}
	switch {
	case errors.Is(err, connection.ErrUnknown), errors.Is(err, connection.ErrFull), errors.Is(err, connection.ErrNoAddress):
		http.Error(w, upperFirst(err.Error())+".", http.StatusConflict)
	case err != nil:
		slog.Error("save game servers", "err", err)
		http.Error(w, "Couldn't save the change: "+err.Error(), http.StatusInternalServerError)
	default:
		http.Redirect(w, r, "/admin/connection", http.StatusSeeOther)
	}
}

// freshServers looks up old addresses first, but doesn't wait long for it.
func (a *admin) freshServers(ctx context.Context) []servers.Server {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := a.servers.Refresh(ctx); err != nil {
		slog.Warn("some game server addresses may be old", "err", err)
	}
	return a.servers.List()
}

// trial is a server in the result of a test.
type trial struct {
	hop
	City string
}

// testGame tests the servers of one game and answers with the result, ready
// to put on the page.
func (a *admin) testGame(w http.ResponseWriter, r *http.Request) {
	if a.servers == nil || !a.connection.Status().On {
		http.NotFound(w, r)
		return
	}
	// Longer than the server normally waits for an answer (WriteTimeout in
	// cmd/crayonkat). Try has limits of its own, together 21 seconds with the last ping of
	// each round, and looking up addresses takes up to 2.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(28 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		slog.Warn("more time for the game test", "err", err)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	game := r.PostFormValue("game")
	list := slices.DeleteFunc(a.freshServers(ctx), func(s servers.Server) bool { return s.Game != game })
	if len(list) == 0 {
		http.Error(w, "There are no servers for this game.", http.StatusBadRequest)
		return
	}
	trials, err := a.connection.Try(ctx, list)
	switch {
	case r.Context().Err() != nil:
		return // The window was closed.
	case errors.Is(err, connection.ErrBusy):
		http.Error(w, "The servers are being pinged already. Try again in a few seconds.", http.StatusConflict)
		return
	case errors.Is(err, connection.ErrNoneAnswered):
		http.Error(w, "None of the "+game+" places answered. Is the internet working?", http.StatusBadGateway)
		return
	case err != nil:
		slog.Error("test a game", "game", game, "err", err)
		http.Error(w, "The test didn't work. The reason is in CrayonKat's log.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "connection-test", testView(trials, a.connection.Status().Verdict.Cause), http.StatusOK)
}

type testResult struct {
	Best trial
	Note string
	All  []trial
}

func testView(trials []connection.Trial, cause connection.Cause) testResult {
	var res testResult
	for _, t := range trials {
		h := toHop(t.Server.ID, t.Server.Name(), connection.Box{Numbers: t.Numbers, State: connection.Good})
		h.State, h.Word = playState[t.Play], t.Play.String()
		res.All = append(res.All, trial{hop: h, City: t.Server.City})
	}
	res.Best = res.All[0]
	switch {
	case cause == connection.NoConnection:
		res.Note = "This computer has no network right now, so this says nothing about the servers."
	case cause == connection.Home, cause == connection.HomeOrProvider, cause == connection.Provider:
		res.Note = "Your own connection has trouble right now, so every server looks worse than it is."
	default:
		res.Note = "The best place for you right now."
	}
	return res
}

var playState = map[connection.Play]string{connection.Smooth: "up", connection.Playable: "degraded", connection.Laggy: "down"}

// serverPings asks every game server once, so people can add the nearest.
func (a *admin) serverPings(w http.ResponseWriter, r *http.Request) {
	// Before Start, nothing is sent to anyone.
	if a.servers == nil || !a.connection.Status().On {
		http.NotFound(w, r)
		return
	}
	// The server stops waiting for an answer after 10 seconds (WriteTimeout
	// in cmd/crayonkat).
	ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
	defer cancel()
	pings, err := a.connection.Once(ctx, a.freshServers(ctx))
	if err != nil {
		slog.Warn("ping the game servers", "err", err)
		http.Error(w, "couldn't ping the servers", http.StatusServiceUnavailable)
		return
	}
	ms := make(map[string]int, len(pings))
	for id, rtt := range pings {
		ms[id] = int(rtt.Round(time.Millisecond) / time.Millisecond)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(ms)
}
