package status

import (
	_ "embed"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/places"
	"github.com/aL3xyy/crayonkat/internal/routers"
)

// This file is the map with the way to the picked game server. What's known,
// and what can only be guessed, is decided here. The script only draws it.

// land is the outline of the world without borders, as the path of an SVG. It's
// from Natural Earth (public domain, 1:50m), made simpler and in the Mercator
// projection, with 100 units for a degree of longitude.
//
//go:embed map/land.txt
var land string

type mapCard struct {
	Set         string // The servers in the list. When it changes, they're drawn again.
	StepSet     string // The same for the list of steps.
	City, Game  string
	Playing     bool
	ID          string // Of the server, like the four before.
	Chips       []mapChip
	Ping, Loss  string // Empty if there's nothing measured yet.
	Lead, Note  string
	State       string // Of the lead: up, degraded or empty.
	Checked     string
	Copy        string // For the provider.
	Send        bool   // They should get it.
	Stages      []mapStage
	Rows        []mapRow
	Steps       int    // With the server.
	CheckedPing string // To the server, from the same check as the rows.
	Data        mapData
	Code        string       // Of the country of the server.
	Key         string       // Sets the steps of a past route apart from the ones of this one.
	Past        []pastDetour // Newest first.
}

type mapChip struct {
	ID, Game, City, Note string
	Ping                 string
	Picked               bool
}

// mapStage is one part of the way, summed up.
type mapStage struct {
	N          int
	Name, Ping string // Without an answer the ping is empty.
}

const (
	atHome = iota
	atProvider
	onInternet
)

// mapRow is a step in the list, or several silent ones in a row.
type mapRow struct {
	Step     string
	From, To int    // The dots on the map, from 0.
	Where    string // Whose it is, empty if it didn't answer.
	Place    string // For people, like "Chennai, India" or "Probably near Chennai, India".
	Code     string // Of its country.
	Level    routers.Level
	Network  string // Who runs it.
	Ping     string
}

// mapData is for the script.
type mapData struct {
	Here    *places.Spot `json:"here"`
	Guess   string       `json:"guess"`   // The city if Here is from the internet address, not from a click.
	Looking bool         `json:"looking"` // It's being looked up.
	To      string       `json:"to"`
	Name    string       `json:"name"`  // Under the city of the server, like "CS2 server".
	Ping    float64      `json:"ping"`  // In ms, 0 if there's none.
	Other   float64      `json:"other"` // The faster server in the same city, 0 without a detour.
	Checked bool         `json:"checked"`
	Playing bool         `json:"playing"` // A game has its route checked without the page.
	Servers []mapServer  `json:"servers"`
	Steps   []mapStep    `json:"steps"`
}

type mapServer struct {
	ID   string `json:"id"`
	City string `json:"city"`
	Code string `json:"code,omitempty"`
	places.Spot
	Area bool `json:"area,omitempty"` // Somewhere around there.
}

type mapStep struct {
	Spot   *places.Spot  `json:"at,omitempty"` // Only the first one in a known city.
	City   string        `json:"city,omitempty"`
	Code   string        `json:"code,omitempty"`
	Level  routers.Level `json:"level,omitempty"` // The best one of all routers there.
	Nets   string        `json:"nets,omitempty"`  // Who runs them.
	Same   string        `json:"same,omitempty"`  // In the city of "you", of the "goal" or of the "stop" before it.
	Silent bool          `json:"silent,omitempty"`
	Stage  int           `json:"stage"`
	Info   mapInfo       `json:"info"`
}

// mapInfo is what the box about a step says.
type mapInfo struct {
	Title    string        `json:"title"`
	Code     string        `json:"code,omitempty"`
	Level    routers.Level `json:"level"`
	Why      []string      `json:"why"`
	Network  string        `json:"network"`
	Name     string        `json:"name"`
	Address  string        `json:"address"`
	Ping     string        `json:"ping"`
	Pings    []mapPing     `json:"pings,omitempty"`    // From computers in other cities, the closest first.
	Checking bool          `json:"checking,omitempty"` // They're on their way.
}

type mapPing struct {
	City  string `json:"city"`
	Ping  string `json:"ping"`
	Width int    `json:"width"` // Of its bar, in percent of the slowest.
}

const (
	// sameCity is how many km two places can be apart and still be drawn as one.
	sameCity = 100
	// lossAfter is how many pings it takes until a loss says something.
	lossAfter = 60
)

// toMapCard makes the map. way is the result of the last check, and here is
// where the player is, nil if they didn't say.
func toMapCard(s connection.Status, way *wayCard, here *places.Spot, book Routers) *mapCard {
	if way == nil {
		return nil
	}
	server := s.Game.Server
	c := &mapCard{ID: server.ID, City: server.City, Game: server.Game, Playing: s.Playing == server.Game, Lead: way.Lead, State: way.State, Checked: way.Checked, Copy: way.Copy, Send: way.Send}
	c.Data = mapData{Here: here, To: server.ID, Name: server.Game + " server", Ping: inMs(s.Game.Numbers.Average), Checked: way.Checked != "", Servers: []mapServer{}, Steps: []mapStep{}}
	if server.StandIn {
		c.Data.Name = "Stands in for " + server.Game
	}
	c.Data.Playing = c.Playing
	if p, ok := places.OfCity(server.City); ok {
		c.Code = flagOf(p.Code)
	}
	if s.Game.Numbers.Average > 0 {
		c.Ping = shortTime(s.Game.Numbers.Average)
	}
	if s.Way.Ping > 0 {
		c.CheckedPing = shortTime(s.Way.Ping)
	}
	if n := s.Long; n.Measured >= lossAfter {
		c.Loss = strconv.FormatFloat(math.Round(1000*float64(n.Lost)/float64(n.Measured))/10, 'f', -1, 64) + "%"
	}
	if s.Way.Detour() {
		c.Data.Other = inMs(s.Way.NearPing)
	}
	for _, b := range s.Servers {
		chip := mapChip{ID: b.Server.ID, Game: b.Server.Game, City: b.Server.City, Note: b.Server.Game, Picked: b.Server.ID == server.ID}
		if chip.Picked && c.Playing {
			chip.Note = "Playing now"
		}
		if b.Numbers.Average > 0 {
			chip.Ping = shortTime(b.Numbers.Average)
		}
		c.Chips = append(c.Chips, chip)
		c.Set += fmt.Sprintf("%s %t %s|", chip.ID, chip.Picked, chip.Note)
		if p, ok := places.OfCity(b.Server.City); ok {
			c.Data.Servers = append(c.Data.Servers, mapServer{b.Server.ID, b.Server.City, flagOf(p.Code), p.Spot, p.Region})
		}
	}
	c.addSteps(s, here, book)
	c.StepSet = fmt.Sprint(way.Set, c.Rows)
	c.Note = mapNote(s, c.Data)
	return c
}

// addSteps fills in the routers on the way, and what's known about where they
// are.
func (c *mapCard) addSteps(s connection.Status, here *places.Spot, book Routers) {
	goal, _ := places.OfCity(s.Game.Server.City)
	hops := make([]routers.Hop, len(s.Way.Routers))
	for i, r := range s.Way.Routers {
		hops[i] = routers.Hop{Address: r.Address, Ping: r.Ping, Private: connection.Inside(r.Address)}
		if book != nil && r.Address.IsValid() && !hops[i].Private {
			hops[i].Facts, _ = book.Get(r.Address)
		}
	}
	guesses := routers.Estimate(here, hops, routers.Goal{Place: goal, Ping: s.Way.Ping})
	stage := atHome
	stop := -1 // The last step with a place of its own.
	pings := map[int]string{}
	for i, r := range s.Way.Routers {
		n, g := fmt.Sprint(i+1), guesses[i]
		if !r.Address.IsValid() {
			c.Data.Steps = append(c.Data.Steps, mapStep{Silent: true, Stage: stage, Info: mapInfo{Title: "No response", Why: g.Why}})
			c.addRow(mapRow{Step: n, From: i, To: i})
			continue
		}
		row := mapRow{Step: n, From: i, To: i, Where: wayWhere(i, r.Address, s.Tunnel), Level: g.Level, Network: networkOf(hops[i].Facts), Ping: shortTime(r.Ping)}
		row.Place = row.Where
		switch row.Where {
		case whereRouter, whereLocal:
			stage = atHome
		case "Internet":
			stage = onInternet
			row.Place, row.Code = placeOf(g), flagOf(g.Code)
		default:
			stage = atProvider
		}
		pings[stage] = row.Ping
		step := mapStep{Stage: stage, Info: mapInfo{row.Place, row.Code, g.Level, g.Why, row.Network, strings.TrimSuffix(hops[i].Facts.Name, "."), r.Address.String(), row.Ping, pingsFrom(hops[i].Facts.Check), hops[i].Facts.Checking}}
		if asn := hops[i].Facts.Owner.ASN; asn != "" {
			step.Info.Network += " (AS" + asn + ")"
		}
		if g.Level == routers.Medium || g.Level == routers.High || g.Near || g.Rough {
			switch {
			case stop >= 0 && places.Distance(*c.Data.Steps[stop].Spot, g.Spot) < sameCity:
				step.Same = "stop"
				c.Data.Steps[stop].join(g.Level, row.Network)
			case places.Distance(*here, g.Spot) < sameCity:
				step.Same = "you"
			case goal.Name != "" && !goal.Region && places.Distance(goal.Spot, g.Spot) < sameCity:
				step.Same = "goal"
			default:
				stop = i
				step.Spot, step.City, step.Code = &g.Spot, g.City, row.Code
				step.join(g.Level, row.Network)
			}
		}
		c.addRow(row)
		c.Data.Steps = append(c.Data.Steps, step)
	}
	c.Steps = len(c.Data.Steps) + 1
	if len(c.Rows) == 0 {
		return
	}
	second := "Your provider"
	if s.Tunnel {
		second = whereVPN
	}
	for n, name := range []string{"Your network", second, "Internet"} {
		// Without an answer nobody knows where the provider's part begins.
		if ping, ok := pings[n]; ok || n == onInternet {
			c.Stages = append(c.Stages, mapStage{n, name, ping})
		}
	}
}

func pingsFrom(c routers.Check) []mapPing {
	var slowest float64
	for _, r := range c.Replies {
		slowest = max(slowest, r.MS)
	}
	var list []mapPing
	for _, r := range c.Replies {
		p := mapPing{City: r.City, Ping: "No response"}
		if r.MS > 0 {
			p.Ping, p.Width = shortTime(time.Duration(r.MS*float64(time.Millisecond))), max(int(100*r.MS/slowest+.5), 2)
		}
		list = append(list, p)
	}
	return list
}

// join adds a router to a stop.
func (s *mapStep) join(level routers.Level, network string) {
	if order := []routers.Level{routers.Unknown, routers.Low, routers.Medium, routers.High}; slices.Index(order, level) > slices.Index(order, s.Level) {
		s.Level = level
	}
	if network != "" && !slices.Contains(strings.Split(s.Nets, ", "), network) {
		s.Nets = strings.TrimPrefix(s.Nets+", "+network, ", ")
	}
}

// placeOf is a guess in words. Only a good one gets the city without a "probably".
func placeOf(g routers.Guess) string {
	city := g.City
	if g.Country != "" && g.Country != city {
		city += ", " + g.Country
	}
	switch {
	case city == "":
		return "Location unknown"
	case g.Near:
		return "Probably near " + city
	case g.Rough:
		return "Probably " + city
	case g.Level == routers.Low:
		return "Possibly " + city
	}
	return city
}

// addRow joins a row with the one before it if they'd say the same. On the
// internet they stay apart: a jump of the ping there is worth seeing.
func (c *mapCard) addRow(r mapRow) {
	if last := len(c.Rows) - 1; last >= 0 && r.Where != "Internet" {
		if was := &c.Rows[last]; was.Where == r.Where && was.Network == r.Network {
			was.To, was.Ping = r.To, r.Ping
			was.Step = fmt.Sprintf("%d to %d", was.From+1, r.To+1)
			return
		}
	}
	c.Rows = append(c.Rows, r)
}

// networkOf is who runs a router. If nobody knows, the end of its name says it.
func networkOf(f routers.Facts) string {
	if f.Owner.Name != "" {
		return f.Owner.Name
	}
	parts := strings.Split(strings.TrimSuffix(f.Name, "."), ".")
	keep := 2
	if n := len(parts); n > 2 && len(parts[n-1]) == 2 && len(parts[n-2]) <= 3 { // Like "example.com.om".
		keep = 3
	}
	return strings.Join(parts[max(len(parts)-keep, 0):], ".")
}

// lookUpRouters finds out about the routers on the way, if nobody did yet. again
// is for the button: it also asks a source that failed the last time.
func (a *admin) lookUpRouters(way connection.Way, again bool) {
	if a.routers == nil {
		return
	}
	var list, all []netip.Addr
	for _, r := range way.Routers {
		if !r.Address.IsValid() || connection.Inside(r.Address) {
			continue
		}
		all = append(all, r.Address)
		if _, asked := a.routers.Get(r.Address); again || !asked {
			list = append(list, r.Address)
		}
	}
	if len(list) > 0 {
		a.routers.Look(list, all, way.Server.City)
	}
}

// mapNote says in a few words what the check found.
func mapNote(s connection.Status, d mapData) string {
	city, goes := s.Game.Server.City, "Your traffic goes through "
	var via []string
	for _, step := range d.Steps {
		if step.City != "" && step.Level != routers.Low && !slices.Contains(via, step.City) {
			via = append(via, step.City)
			if step.Level != routers.High {
				goes = "Your traffic most likely goes through "
			}
		}
	}
	through := strings.Join(via, ", ")
	if n := len(via); n > 1 {
		through = strings.Join(via[:n-1], ", ") + " and " + via[n-1]
	}
	switch {
	case !d.Checked:
		return "CrayonKat checks the path of your traffic automatically. The result appears here in about 10 seconds."
	case s.Way.Ping == 0:
		return "The route can't be compared right now. Please try again in a few minutes."
	case s.Way.Detour():
		faster := fmt.Sprintf("Another server in %s responds %s faster.", city, shortTime(s.Way.Ping-s.Way.NearPing))
		if s.Tunnel {
			faster += " Your VPN or traffic mode chooses the route. Turn it off and check again to compare."
		}
		if through != "" {
			return goes + through + " first. " + faster
		}
		if s.Tunnel {
			return faster
		}
		return faster + " The route does not reveal where the detour leads."
	case s.Way.NearPing == 0:
		alone := "There is no other server in " + city + " to compare with. This doesn't mean there is a problem."
		if through != "" {
			return goes + through + ". " + alone
		}
		return alone
	case through != "":
		return goes + through + "."
	}
	return "Your traffic most likely takes a normal route."
}

// whereIsHome is the place someone clicked on, or about where their internet
// address is. city is only set for the second one.
func (a *admin) whereIsHome(s connection.Status) (at *places.Spot, city string, looking bool) {
	if at := a.menu.Place(); at != nil {
		return at, "", false
	}
	// Through a VPN, the address is where the VPN is.
	if a.home == nil || s.Tunnel || !s.Router.Address.IsValid() {
		return nil, "", false
	}
	at, city, looking = a.home.Where(network(s))
	if at != nil && city == "" {
		city = "this area"
	}
	return at, city, looking
}

// setPlace saves where the player is on the map. Two empty fields remove it.
func (a *admin) setPlace(w http.ResponseWriter, r *http.Request) {
	lat, lon := r.PostFormValue("lat"), r.PostFormValue("lon")
	var at *places.Spot
	if lat != "" || lon != "" {
		y, errLat := strconv.ParseFloat(lat, 64)
		x, errLon := strconv.ParseFloat(lon, 64)
		at = &places.Spot{Lat: y, Lon: x}
		if errLat != nil || errLon != nil || !at.Valid() {
			http.Error(w, "There is no such place.", http.StatusBadRequest)
			return
		}
	}
	if err := a.menu.SetPlace(at); err != nil {
		slog.Error("save the place on the map", "err", err)
		http.Error(w, "Your location couldn't be saved.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveLand is separate from the page, which only loads it once the map is in
// view.
func serveLand(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	fmt.Fprint(w, land)
}
