package status

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

// connectionPage is what connection.html shows.
type connectionPage struct {
	pingLimits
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
	Way              *wayCard      // To the picked server, nil if there's none.
	Map              *mapCard      // Like Way.
	Outages          []outageMonth // Newest first.
	Riot             []riotNotice
	Played           []playedRow  // Newest first.
	Playing          string       // The game that runs now.
	Follow           bool         // It notices games by itself.
	Vacant           bool         // There's no game server after the internet.
	Cards            []placedCard // Where the parts of the page are.
	Layout           connectionLayout
}

// serverRow is a game server in the list.
type serverRow struct {
	hop
	Picked bool
	On     bool      // Picked, and not taken off the route.
	Shown  bool      // On the Status page too.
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
		switch {
		case s.On:
			id += "*"
		case s.Picked:
			id += "-"
		}
		ids = append(ids, id)
	}
	return strings.Join(ids, " ")
}

// hop is one box: the router, the internet or the game server.
type hop struct {
	ID, Name string
	Link     ping.Link // Only on the router, like the three after it.
	WiFi     string    // Its name, or just "WiFi".
	Model    string
	Speed    connection.Speed
	Game     string // Only on game servers.
	CanHide  bool   // It can be taken off the route.
	About    string
	State    string // Like above, "" if there's nothing to say.
	Word     string
	Measured bool // Without it there are no numbers.
	// Broken stops the pulse on the line before it.
	Broken             bool
	Ping, Jitter, Loss string
	Naming             string         // On the internet: if the provider's name is "on" or "off". Empty without that choice.
	Through            through        // Only on the internet.
	Server             servers.Server // Only on the game's box, like IP.
	IP                 string         // The address that's pinged now, empty if it isn't known.
}

func (a *admin) connectionView(ctx context.Context) connectionPage {
	s := a.connection.Status()
	p := connectionPage{On: s.On, Fail: s.Err != nil, State: "waiting", Playing: s.Playing, Follow: s.Follow}
	measuring := s.On && s.Err == nil
	if measuring {
		p.Way = toWayCard(s, time.Now())
		if p.Way != nil {
			a.lookUpRouters(s.Way, false)
			here, city, looking := a.whereIsHome(s)
			p.Map = toMapCard(s, p.Way, here, a.routers)
			p.Map.Data.Guess, p.Map.Data.Looking = city, looking
			p.Map.Past = a.pastDetours(ctx, here, city)
		}
	}
	p.Outages, p.Played = a.outageMonths(ctx, measuring), a.playedGames(ctx, measuring)
	if !s.On || p.Fail {
		p.Cat = a.menu.cat(resting)
		return p
	}
	p.Riot = a.riotNotices(s.Servers)
	standard, wide := a.menu.layout(), a.menu.wideLayout()
	p.Cards, p.Layout = placeCards(standard, wide), newConnectionLayout(standard, wide)
	p.State = placeState(s.Verdict.State)
	p.Cat = a.menu.cat(gaming)
	if s.Verdict.Cause == connection.LineBusy {
		p.State = "busy" // Not a problem to fix, so no warning color.
	}
	p.Lead, p.Word, p.Tail, p.Note = verdictText(s)
	router := toHop("router", "Your router", s.Router)
	router.Link, router.WiFi = s.Link, cmp.Or(s.WiFi, "WiFi")
	router.Speed = s.Speed
	if a.router != nil {
		router.Model = a.router.Model(s.Router.Address, string(s.Link)+" "+s.WiFi)
	}
	if s.Router.State == connection.None {
		router.About = "None on this network"
	}
	internet := toHop("internet", "Internet", s.Internet)
	internet.About = "Through your provider"
	if s.Busy {
		internet.busy()
	}
	if a.provider != nil {
		name, on := a.provider.Name(network(s))
		internet.Naming = "off"
		if on {
			internet.Naming = "on"
		}
		if name != "" {
			internet.About = name
		}
	}
	internet.Through = a.toThrough(s)
	p.Hops = []hop{router, internet}
	// Only a server the player added. Nobody should find one here that they
	// don't play on.
	if s.Game.State != connection.None && !s.OffRoute {
		game := toHop("game", s.Game.Server.Name(), s.Game)
		game.About, game.Game = s.Game.Server.Note(), s.Game.Server.Game
		game.Server = s.Game.Server
		if s.Busy && internet.State == "busy" { // Its pings wait in the same line.
			game.busy()
		}
		game.CanHide = s.Playing != s.Game.Server.Game // It would come right back.
		if s.Game.Address.IsValid() {
			game.IP = s.Game.Address.String()
		}
		p.Hops = append(p.Hops, game)
	}
	p.Vacant = len(p.Hops) == 2
	for _, b := range s.Servers {
		row := serverRow{hop: toHop(b.Server.ID, b.Server.Name(), b), Picked: b.Picked, On: b.Picked && !s.OffRoute, Bars: pingBars(b.Minute, b.Numbers.Average)}
		row.About, row.Game, row.Shown = b.Server.Note(), b.Server.Game, len(a.monitorsOf(b.Server.ID)) > 0
		p.Servers = append(p.Servers, row)
	}
	return p
}

// mbitText is a speed as text. The page has the same in JavaScript, rate() in
// connection.html.
func mbitText(mbit float64) string {
	switch {
	case mbit < .05:
		return "0 Mbit/s"
	case mbit < 9.95:
		return fmt.Sprintf("%.1f Mbit/s", mbit)
	case mbit < 999.5:
		return fmt.Sprintf("%.0f Mbit/s", mbit)
	}
	return fmt.Sprintf("%.1f Gbit/s", mbit/1000)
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
		return "The problem is likely ", "your home network", "", "Your router is responding slowly or not at all. Try a cable, or move closer to it."
	case connection.HomeOrProvider:
		return "The problem is likely ", "your home network or your provider", "", "Your router can't be measured, so the cause could be either of them."
	case connection.Provider:
		return "The problem is likely ", "your provider", "", "Your router works well, but the connection beyond it has problems. Another device that uses a lot of data can also cause this."
	case connection.LineBusy:
		return "Your connection is ", "under load", "", "A large download or upload on this PC is likely slowing down your connection. Games may lag until it finishes."
	case connection.GameServer:
		return "The problem is likely ", "the route to " + s.Game.Server.Name(), "", "Your router and your internet connection work well. Another server may be better right now."
	}
	if s.Internet.Err != nil {
		return "Your connection can't be measured right now", "", "", "This is a problem with CrayonKat, not your connection. Details are in its log."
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
	if s.Game.State == connection.Good && !s.OffRoute {
		names = append(names, s.Game.Server.Name())
	}
	switch len(names) {
	case 0: // The headline is a few seconds behind the boxes.
		return "No problems so far."
	case 1:
		if names[0] == "internet" {
			names[0] = "the internet"
		}
		return upperFirst(names[0]) + " is responding normally."
	}
	last := len(names) - 1
	return upperFirst(strings.Join(names[:last], ", ")) + " and " + names[last] + " are responding normally."
}

func upperFirst(s string) string {
	_, n := utf8.DecodeRuneInString(s) // It can start with a name like "über".
	return strings.ToUpper(s[:n]) + s[n:]
}

// busy says that a download or upload makes the pings slow, if they are.
func (h *hop) busy() {
	if h.State == "degraded" || h.State == "down" {
		h.State, h.Word, h.Broken = "busy", "Under load", false
	}
}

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

// aTime is one written by shortTime, with a "jitter" in front if it's that.
var aTime = regexp.MustCompile(`(?i)(jitter )?\b(\d+(?:\.\d+)?) ms\b`)

// pingColor is the CSS class for a ping like "47 ms", empty if it's not one. It
// says how good that is to play with, not if the place is fine: a server far
// away can be steady and still be slow.
func pingColor(ping string) string {
	return timeColor(ping, connection.SmoothUnder, connection.PlayableUnder)
}

// jitterColor is the same for a jitter. A few ms are already a lot there.
func jitterColor(jitter string) string {
	return timeColor(jitter, connection.UnstableJitter, connection.BadJitter)
}

func timeColor(text string, degraded, down time.Duration) string {
	m := aTime.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	n, err := strconv.ParseFloat(m[2], 64)
	if err != nil {
		return ""
	}
	switch d := time.Duration(n * float64(time.Millisecond)); {
	case d < degraded:
		return "ms-up"
	case d < down:
		return "ms-degraded"
	}
	return "ms-down"
}

// colored gives every ping and jitter in a text its color.
func colored(text string) template.HTML {
	return template.HTML(aTime.ReplaceAllStringFunc(template.HTMLEscapeString(text), func(s string) string {
		word, color := aTime.FindStringSubmatch(s)[1], pingColor
		if word != "" {
			color = jitterColor
		}
		return word + `<span class="` + color(s) + `">` + s[len(word):] + "</span>"
	}))
}

// pingLimits are the same limits in ms, for the scripts that show pings.
type pingLimits struct{}

func (pingLimits) Smooth() int64   { return connection.SmoothUnder.Milliseconds() }
func (pingLimits) Playable() int64 { return connection.PlayableUnder.Milliseconds() }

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
	p := a.connectionView(r.Context())
	p.Nav = a.nav(r, "connection")
	if p.On && a.servers != nil {
		p.Games = a.games()
	}
	render(w, "connection", p, http.StatusOK)
}

// games are all servers, game by game.
func (a *admin) games() []gameServers {
	var all []gameServers
	for _, s := range a.servers.List() {
		if n := len(all); n == 0 || all[n-1].Game != s.Game {
			all = append(all, gameServers{Game: s.Game})
		}
		g := &all[len(all)-1]
		g.Servers = append(g.Servers, s)
	}
	return all
}

// server finds a game server in the list.
func (a *admin) server(id string) (servers.Server, bool) {
	if a.servers == nil {
		return servers.Server{}, false
	}
	list := a.servers.List()
	i := slices.IndexFunc(list, func(s servers.Server) bool { return s.ID == id })
	if i < 0 {
		return servers.Server{}, false
	}
	return list[i], true
}

// monitorsOf are the monitors for a game server. Someone can add two.
func (a *admin) monitorsOf(id string) []scheduler.Monitor {
	return slices.DeleteFunc(a.monitors.List(), func(m scheduler.Monitor) bool { return m.Target != probe.GameScheme+id })
}

// showServer puts a game server on the Status page, as a monitor like any
// other: with its history, and alerts when it goes down.
func (a *admin) showServer(id string) error {
	if len(a.monitorsOf(id)) > 0 {
		return nil
	}
	s, ok := a.server(id)
	if !ok {
		return connection.ErrUnknown
	}
	err := a.monitors.Add(gameMonitor(s))
	var invalid *scheduler.InvalidError
	if errors.As(err, &invalid) && invalid.Field == "name" {
		return errNameTaken{s.Name()}
	}
	return err
}

type errChanged struct{ name string }

func (e errChanged) Error() string {
	return e.name + " was changed in the dashboard, so you need to remove it there"
}

type errNameTaken struct{ name string }

func (e errNameTaken) Error() string {
	return "there's another monitor called " + e.name + ". Rename that one first"
}

// hideServer only removes a monitor that showServer would make again just like
// that. Its history comes back then. The dashboard removes the others, with a
// question first.
func (a *admin) hideServer(id string) error {
	list := a.monitorsOf(id)
	s, _ := a.server(id)
	for _, m := range list {
		if m != gameMonitor(s) {
			return errChanged{m.Name}
		}
	}
	for _, m := range list {
		if err := a.monitors.Delete(m.Name); err != nil && !errors.Is(err, ErrNoMonitor) {
			return err
		}
	}
	return nil
}

func gameMonitor(s servers.Server) scheduler.Monitor {
	return scheduler.Monitor{Name: s.Name(), Target: probe.GameScheme + s.ID, Interval: defaultFormInterval}
}

// connectionLive is only the part that changes. An open page asks for it
// every second.
func (a *admin) connectionLive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	render(w, "connection-live", a.connectionView(r.Context()), http.StatusOK)
}

func (a *admin) switchConnection(w http.ResponseWriter, r *http.Request) {
	if err := a.connection.SetOn(r.PostFormValue("on") == "1"); err != nil {
		slog.Error("save connection setting", "err", err)
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/connection", http.StatusSeeOther)
}

// changeServers adds, removes or picks a game server, or puts it on the Status
// page.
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
	case "show":
		err = a.showServer(id)
	case "hide":
		err = a.hideServer(id)
	default:
		http.Error(w, "add, remove, pick, show or hide?", http.StatusBadRequest)
		return
	}
	var taken errNameTaken
	var changed errChanged
	switch {
	case errors.As(err, &taken), errors.As(err, &changed), errors.Is(err, connection.ErrUnknown), errors.Is(err, connection.ErrFull), errors.Is(err, connection.ErrNoAddress):
		http.Error(w, upperFirst(err.Error())+".", http.StatusConflict)
	case err != nil:
		slog.Error("save game servers", "err", err)
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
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
		http.Error(w, "Another test is running. Try again in a few seconds.", http.StatusConflict)
		return
	case errors.Is(err, connection.ErrNoneAnswered):
		http.Error(w, "None of the "+game+" servers answered. Check your internet connection.", http.StatusBadGateway)
		return
	case err != nil:
		slog.Error("test a game", "game", game, "err", err)
		http.Error(w, "The test couldn't be completed. Details are in CrayonKat's log.", http.StatusInternalServerError)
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
		res.Note = "This computer has no network right now, so this result doesn't tell you how good the servers are."
	case cause == connection.LineBusy:
		res.Note = "A large download or upload is running on this PC, so every server looks worse than it is."
	case cause == connection.Home, cause == connection.HomeOrProvider, cause == connection.Provider:
		res.Note = "Your own connection has problems right now, so every server looks worse than it is."
	default:
		res.Note = "This is your best server right now."
	}
	return res
}

var playState = map[connection.Play]string{connection.Smooth: "up", connection.Playable: "degraded", connection.Laggy: "down"}

// serverPings asks every game server once, or only those of one game, so people
// can pick the nearest.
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
	list := a.freshServers(ctx)
	if game := r.FormValue("game"); game != "" {
		list = slices.DeleteFunc(list, func(s servers.Server) bool { return s.Game != game })
		if len(list) == 0 {
			http.NotFound(w, r)
			return
		}
	}
	pings, err := a.connection.Once(ctx, list)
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

// network is what tells one network from another for the provider's name. A
// tunnel like the Cloudflare 1.1.1.1 app's keeps the router, but the internet
// is reached through Cloudflare then.
func network(s connection.Status) string {
	if s.Tunnel {
		return s.Router.Address.String() + " tunnel"
	}
	return s.Router.Address.String()
}
