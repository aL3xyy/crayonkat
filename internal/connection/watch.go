package connection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
	"github.com/aL3xyy/crayonkat/internal/game"
	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/servers"
	"github.com/aL3xyy/crayonkat/internal/traffic"
)

const (
	// answerWithin is how long a ping waits. For a game, a later answer is
	// as good as none.
	answerWithin = time.Second
	// lookAgain is how often the router is looked up. Laptops change networks.
	lookAgain = 10 * time.Second
	// switchTakes is how many seconds Windows may lose packets while Net Fusion
	// turns on or off. Shorter than unseenAfter, or it would look like sleep.
	switchTakes = 8
)

// internetHosts are Cloudflare and Google. If one stops and the other still
// answers, the host has the problem and not the connection.
var internetHosts = []netip.Addr{
	netip.AddrFrom4([4]byte{1, 1, 1, 1}),
	netip.AddrFrom4([4]byte{8, 8, 8, 8}),
}

// The first two places, in the order packets pass them. After them come the
// game servers the player added.
const (
	router = iota
	internet
	firstServer
)

// MaxServers is how many game servers can be watched. Each one is a ping
// every second.
const MaxServers = 8

type pinger interface {
	Ping(netip.Addr, time.Duration) (ping.Reply, error)
	PingRouter(addr netip.Addr, ttl uint8, timeout time.Duration) (ping.Reply, error)
	Close()
}

// Catalog knows the game servers and their addresses.
type Catalog interface {
	Find(id string) (servers.Server, bool)
	List() []servers.Server
	Refresh(ctx context.Context) error
}

type settings struct {
	On      bool     `json:"on,omitzero"`
	Servers []string `json:"servers,omitempty"` // IDs in the catalog, as they were added.
	Picked  string   `json:"picked,omitempty"`  // The one the headline is about.
	Google  bool     `json:"google,omitzero"`   // Ping it for the internet, and not Cloudflare.

	// OffRoute leaves the picked server out of the boxes at the top and the
	// headline, except while its game runs.
	OffRoute bool `json:"off_route,omitzero"`

	NoFollow bool              `json:"no_follow,omitzero"` // Don't look which game runs.
	Last     map[string]string `json:"last,omitempty"`     // The server picked last, for each game.
	Skip     []string          `json:"skip,omitempty"`     // Games whose last server was taken off, so none is added by itself.
}

// place is the router, the internet or a game server, and what's known about
// it.
type place struct {
	server   servers.Server // Empty for the first two.
	hosts    hosts          // Empty if there's no such place, like no router.
	track    track
	answered bool  // Ever, at least one of the hosts.
	err      error // A mistake of ours in the last ping, not a lost one.
	// blocked: a VPN refuses pings to the router at home, though the internet
	// answers through it. Then the router can't be measured.
	blocked bool
}

// Watch pings all places once a second while it's on. It starts off, and
// without a game server: nobody should find out by accident that it sends
// something to someone every second.
type Watch struct {
	path   string // Where the settings are saved.
	known  Catalog
	open   func() (pinger, error)
	route  func() (ping.Route, error)
	now    func() time.Time
	wake   chan struct{} // Turned on.
	once   chan struct{} // Held while the whole list is pinged.
	trying chan struct{} // Held by Try, Checkup and CheckWay.
	asking flights
	fill   func(ctx context.Context, up bool, most int64, moved *atomic.Int64) error
	lookUp func(ctx context.Context, server string) (time.Duration, error)
	games  func() ([]string, error) // Which ones run now.
	moved  func(card uint32) (in, out uint64, ok bool)

	refreshed atomic.Int64 // When a check last looked up addresses, Unix seconds.

	mu      sync.Mutex
	saved   settings
	paused  bool               // Checkup fills the line, so the pings would only measure that.
	cut     int64              // Until this second, a lost ping is because of Net Fusion.
	cancel  context.CancelFunc // Ends the pings that run now.
	places  []place            // Whoever changes the length calls cancel too, see ping.
	looked  time.Time          // When the router was last looked up.
	link    ping.Link
	tunnel  bool // Through a tunnel, see ping.Route.
	network int  // Counts up with every other network, so a slow check can tell.
	wifi    string
	card    uint32 // The WiFi or cable adapter, 0 if it isn't known.
	meter   meter
	speed   Speed
	speeds  []Speed // As far back as the boxes look, oldest first.
	quiet   int     // Seconds in a row without much traffic.
	wasSlow bool    // The internet had trouble while it was quiet.
	// wasPaused is paused at the last reading of the speed.
	wasPaused bool
	adapter   string
	dns       []netip.Addr // Never changed in place, Status hands it out.
	near      near
	nearOn    int // The network it's about.
	shown     steady

	linkBefore ping.Link // The one until linkSince. The game's pings are counted a bit late.
	linkSince  int64

	log    outages
	online func(context.Context) bool // Can it reach the internet without a ping?
	report func(Outage)
	minute func(Minute)
	noted  int64 // Every minute before this one was handed over.
	seen   int64 // When note last ran.
	err    error // Why it can't ping at all.

	playing playing
	running map[string]int64 // When each game was last seen.
	ways    map[string]Way   // The last check of each server, on this network.
	session func(Session)
}

// Status is what the page shows.
type Status struct {
	On       bool
	Follow   bool   // It notices games by itself.
	Playing  string // The game that runs now, "" if there's none.
	Err      error  // Why it can't ping at all, though it's on.
	Verdict  Verdict
	Link     ping.Link // WiFi or cable, "" if it can't tell.
	WiFi     string    // Its name, "" if it isn't known.
	Tunnel   bool      // Through a tunnel like the Cloudflare 1.1.1.1 app's.
	Adapter  string    // What Windows calls the adapter in use, the tunnel's if there's one.
	DNS      []netip.Addr
	Speed    Speed // Between this computer and the router.
	Busy     bool  // It moves so much that pings have to wait.
	Router   Box
	Internet Box
	Provider time.Duration // The usual ping to one of its routers, 0 if it isn't known.
	Servers  []Box         // In the order they were added.
	Game     Box           // The picked one of them. Its state is None if there's none.
	OffRoute bool          // The picked one isn't part of the route and the verdict now.
	Way      Way           // To the picked one. Checked is zero if it wasn't yet.
	Long     Numbers       // Of the picked one, over the last 10 minutes.
}

// Box is one place, summed up over the last 30 seconds.
type Box struct {
	Server  servers.Server // Empty for the router and the internet.
	Picked  bool
	Address netip.Addr // Not valid if there's no such place.
	State   State
	Numbers Numbers
	Minute  []Ping // The last minute, oldest first. Only for a game server.
	Err     error  // Why the last ping couldn't be sent. Our mistake, not the connection's.
}

// New returns a watch with its settings saved at path. A missing file means
// off, and so does a broken one.
func New(path string, known Catalog) *Watch {
	w := &Watch{
		path:    path,
		known:   known,
		open:    func() (pinger, error) { return ping.New() },
		route:   func() (ping.Route, error) { return ping.RouteTo(internetHosts[0]) },
		now:     time.Now,
		wake:    make(chan struct{}, 1),
		once:    make(chan struct{}, 1),
		trying:  make(chan struct{}, 1),
		report:  func(Outage) {},
		minute:  func(Minute) {},
		online:  canConnect,
		fill:    traffic.Fill,
		lookUp:  LookUpTime,
		games:   game.Running,
		moved:   ping.Moved,
		session: func(Session) {},
		running: map[string]int64{},
		ways:    map[string]Way{},
	}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &w.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.saved = settings{}
		slog.Warn("connection settings unreadable, leaving it off", "file", path, "err", err)
	}
	// One that a newer version knew, or a file someone edited.
	seen := map[string]bool{}
	w.saved.Servers = slices.DeleteFunc(w.saved.Servers, func(id string) bool {
		_, ok := known.Find(id)
		twice := seen[id]
		seen[id] = true
		return !ok || twice
	})
	w.saved.Servers = w.saved.Servers[:min(len(w.saved.Servers), MaxServers)]
	w.saved.fixPick()
	w.forget()
	return w
}

// fixPick makes sure the picked server is one of the list.
func (s *settings) fixPick() {
	if slices.Contains(s.Servers, s.Picked) {
		return
	}
	s.Picked = ""
	if len(s.Servers) > 0 {
		s.Picked = s.Servers[0]
	}
}

// forget starts over with nothing measured. mu must be held.
func (w *Watch) forget() {
	w.noteAll(everyone)
	w.stopPlaying(Unseen)
	clear(w.running)
	clear(w.ways)
	w.tell(w.log.stop())
	w.looked, w.link, w.tunnel, w.shown, w.err = time.Time{}, "", false, steady{}, nil
	w.adapter, w.dns, w.wifi, w.near = "", nil, "", near{}
	w.card, w.meter, w.speed, w.speeds = 0, meter{}, Speed{}, nil
	w.quiet, w.wasSlow = 0, false
	w.places = []place{
		router:   {},
		internet: w.saved.internet(),
	}
	for _, id := range w.saved.Servers {
		s, _ := w.known.Find(id)
		w.places = append(w.places, serverPlace(s))
	}
}

// internet is the place with nothing measured. Its hosts are known to answer
// pings. If they don't, it's never because they ignore them.
func (s settings) internet() place {
	h := hosts{addrs: internetHosts}
	if s.Google {
		h.main = 1
	}
	return place{hosts: h, answered: true}
}

func serverPlace(s servers.Server) place {
	return place{server: s, hosts: hosts{addrs: s.Addresses}}
}

// OnOutage sets what hears about times without internet, also about one that's
// still going, once a minute. It mustn't block or call the watch.
func (w *Watch) OnOutage(fn func(Outage)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.report = fn
}

// tell hands over outages. mu must be held.
func (w *Watch) tell(list []Outage) {
	for _, o := range list {
		w.report(o)
	}
}

// Run pings while it's on, until ctx is done.
func (w *Watch) Run(ctx context.Context) {
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.tell(w.log.stop())
		w.noteAll(everyone)
		w.stopPlaying(Unseen)
	}()
	for ctx.Err() == nil {
		w.mu.Lock()
		on := w.saved.On
		w.err = nil // From the try before this one.
		select {
		case <-w.wake: // It's about the switch that was just read.
		default:
		}
		pinging, cancel := context.WithCancel(ctx)
		w.cancel = cancel
		w.mu.Unlock()
		var err error
		if on {
			err = w.measure(pinging)
		}
		cancel()
		if on && err == nil {
			continue // Turned off, or a server was added or taken off.
		}
		if err != nil {
			slog.Warn("can't measure the connection", "err", err)
			w.mu.Lock()
			w.err = err
			w.mu.Unlock()
		}
		select {
		case <-ctx.Done():
		case <-w.wake:
		}
	}
}

// measure pings all places until ctx is done. It returns after the last ping
// is back, so there are never two of these at work.
func (w *Watch) measure(ctx context.Context) error {
	w.mu.Lock()
	pingers := make([]pinger, len(w.places)+1) // The last one is for the provider.
	w.mu.Unlock()
	for i := range pingers {
		p, err := w.open()
		if err != nil {
			return err
		}
		// One each: a handle only does one ping at a time, and a place that
		// doesn't answer mustn't hold up the others.
		defer p.Close()
		pingers[i] = p
	}
	var wg sync.WaitGroup
	defer wg.Wait() // Runs before the Close calls above.
	places := pingers[:len(pingers)-1]
	each := time.Second / time.Duration(len(places))
	for i, p := range places {
		wg.Go(func() {
			// Spread over the second, so they don't leave as a burst.
			offset := time.Duration(i) * each
			eachSecond(ctx, w.now, offset, func(second int64) { w.ping(ctx, i, p, second) })
		})
	}
	wg.Go(func() {
		// Half a second away from the internet's ping. A search gets as far as
		// the same address, and two pings to it at once can lose an answer. The
		// bit more keeps it off the router's ping.
		offset := (internet*each + 550*time.Millisecond) % time.Second
		eachSecond(ctx, w.now, offset, func(second int64) { w.pingProvider(ctx, pingers[len(places)], second) })
	})
	if len(places) > firstServer {
		wg.Go(func() { w.keepAddresses(ctx) })
	}
	wg.Go(func() { w.watchGames(ctx) })
	wg.Go(func() { eachSecond(ctx, w.now, 0, func(int64) { w.readSpeed() }) })
	wg.Go(func() {
		eachSecond(ctx, w.now, 0, func(second int64) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if ctx.Err() == nil {
				w.shown.next(w.verdict(second))
				w.note(w.now().Unix())
			}
		})
	})
	return nil
}

// keepAddresses asks for new addresses now and then. Game servers move, and
// an old address would look like a server that's down.
func (w *Watch) keepAddresses(ctx context.Context) {
	for {
		if err := w.known.Refresh(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("some game server addresses may be old", "err", err)
		}
		w.mu.Lock()
		if ctx.Err() == nil {
			w.newAddresses()
		}
		w.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour): // Refresh decides if it's time.
		}
	}
}

// newAddresses takes over what changed in the catalog. A server keeps its
// history, it's still the same place. mu must be held.
func (w *Watch) newAddresses() {
	for i := firstServer; i < len(w.places); i++ {
		pl := &w.places[i]
		s, ok := w.known.Find(pl.server.ID)
		if !ok || slices.Equal(s.Addresses, pl.server.Addresses) {
			continue
		}
		pl.server = s
		if !slices.Contains(s.Addresses, pl.hosts.addr()) {
			pl.hosts = hosts{addrs: s.Addresses}
			continue
		}
		// The one that's asked now is still there, so stay with it.
		pl.hosts = hosts{addrs: s.Addresses, main: slices.Index(s.Addresses, pl.hosts.addr())}
	}
}

// eachSecond calls do once in every second of the clock, offset after it
// starts, until ctx is done. If do takes longer than a second, the next call
// comes right after it, and the seconds it missed are gone.
func eachSecond(ctx context.Context, clock func() time.Time, offset time.Duration, do func(second int64)) {
	last := clock().Add(-offset).Unix()
	for {
		now := clock().Add(-offset)
		// Not "later than": the clock can be set back, and an hour without
		// pings would follow.
		if second := now.Unix(); second != last {
			last = second
			do(second)
			if ctx.Err() != nil {
				return
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Unix(last+1, 0).Sub(now)):
		}
	}
}

// outcome turns what a ping came back with into what gets written down. An
// error is a mistake of ours, and says nothing about the connection.
func outcome(reply ping.Reply, err error) (Ping, error) {
	switch {
	case err == nil:
		return took(reply.RTT), nil
	case errors.Is(err, ping.ErrNoAnswer):
		return Lost, nil
	case errors.Is(err, ping.ErrNoNetwork):
		return NoNetwork, nil
	}
	return NotMeasured, err
}

// ping sends one ping to a place and writes down what came of it.
func (w *Watch) ping(ctx context.Context, i int, p pinger, second int64) {
	var err error
	if i == router {
		err = w.findRouter(ctx)
	}
	w.mu.Lock()
	if ctx.Err() != nil {
		// Turned off a moment ago, or the list of servers changed. Then i can
		// be another place by now, or none.
		w.mu.Unlock()
		return
	}
	addr, paused := w.places[i].hosts.addr(), w.paused
	w.mu.Unlock()
	if paused {
		return
	}
	if err == nil && !addr.IsValid() {
		return // There's no such place right now.
	}
	var reply ping.Reply
	if err == nil {
		reply, err = w.asking.ping(p, addr)
	}
	result, err := outcome(reply, err)
	if _, ok := result.RTT(); !ok && w.switching() {
		return
	}
	works := i == internet && result == Lost && w.worksAnyway(ctx, second)

	w.mu.Lock()
	defer w.mu.Unlock()
	if ctx.Err() != nil || w.paused {
		return // The same, while this one was on its way.
	}
	pl := &w.places[i]
	if addr != pl.hosts.addr() {
		return // It has a new address since.
	}
	if err != nil && pl.err == nil { // Once, not every second.
		slog.Warn("ping failed", "address", addr, "err", err)
	}
	pl.err = err
	w.note(w.now().Unix())
	w.stopIfLost(w.now().Unix())
	if i == router {
		result = w.homeBlocked(pl, result)
	}
	pl.track.put(second, result)
	if _, ok := result.RTT(); ok {
		pl.answered = true
	}
	if i == internet {
		w.blockedSince(second)
		if works {
			w.tell(w.log.works(second))
		} else {
			w.tell(w.log.next(second, result, w.routerPing(second), w.places[router].answered))
		}
	}
	for _, s := range pl.hosts.heard(second, result) {
		pl.track.erase(s)
	}
}

// Switching is for when Net Fusion turns on or off. The network is gone for a
// moment then, and that's not the router's fault or the provider's. Pings that
// come back still count, and so do all of them in an outage that's going on:
// left out, they would cut it in two.
func (w *Watch) Switching() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cut = w.now().Unix() + switchTakes
}

func (w *Watch) switching() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	left := w.cut - w.now().Unix()
	return !w.log.open && left > 0 && left <= switchTakes // More: the clock was set back.
}

// homeBlocked notices a VPN that blocks the home network: Windows refuses
// every ping to the router at once, while the internet answers through the
// VPN. That's no network problem, so those pings aren't counted. It returns
// what to write down for the router. mu must be held.
func (w *Watch) homeBlocked(pl *place, result Ping) Ping {
	switch {
	case result != NoNetwork:
		if result != NotMeasured {
			pl.blocked = false // Like turning on the VPN's local network sharing.
		}
	case pl.blocked && w.tunnel:
		return NotMeasured
	}
	return result
}

// blockedSince decides homeBlocked, after the internet's ping. The router is
// pinged first in a second, so only both together for a few seconds tell it
// from the moment a real outage ends: the router at home comes back first.
// mu must be held.
func (w *Watch) blockedSince(second int64) {
	pl := &w.places[router]
	if !w.tunnel || pl.blocked || !pl.hosts.addr().IsValid() {
		return
	}
	const together = 3
	refused := pl.track.upTo(second, together)
	answers := w.places[internet].track.upTo(second, together)
	for i := range together {
		if _, ok := answers[i].RTT(); !ok || refused[i] != NoNetwork {
			return
		}
	}
	pl.blocked = true
	// The refused ones before weren't outages either.
	for s := second; s > second-window && pl.track.upTo(s, 1)[0] == NoNetwork; s-- {
		pl.track.erase(s)
	}
}

// worksAnyway asks before a lost ping makes an outage. It takes a second or
// two when the internet is really gone, and those pings are left out.
func (w *Watch) worksAnyway(ctx context.Context, second int64) bool {
	w.mu.Lock()
	due := w.log.due(second)
	w.mu.Unlock()
	return due && w.online(ctx)
}

// canConnect opens a connection to the internet hosts, like a browser would.
func canConnect(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	answers := make(chan bool, len(internetHosts))
	for _, a := range internetHosts {
		go func() {
			conn, err := (&net.Dialer{Control: ping.Around}).DialContext(ctx, "tcp", netip.AddrPortFrom(a, 443).String())
			if err == nil {
				conn.Close()
			}
			answers <- err == nil
		}()
	}
	for range internetHosts {
		if <-answers {
			return true
		}
	}
	return false
}

// routerPing is the newest one that's done. The one of this second can still
// be on its way. mu must be held.
func (w *Watch) routerPing(second int64) Ping {
	last := w.places[router].track.upTo(second, 2)
	if last[1] != NotMeasured {
		return last[1]
	}
	return last[0]
}

// findRouter looks up the router every 10 seconds. Another router is another
// place, so its history starts empty.
func (w *Watch) findRouter(ctx context.Context) error {
	w.mu.Lock()
	recent := !w.looked.IsZero() && time.Since(w.looked) < lookAgain
	w.mu.Unlock()
	if recent {
		return nil
	}
	route, err := w.route()
	w.mu.Lock()
	defer w.mu.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		w.looked = time.Time{} // Look again in a second.
		w.adapter, w.dns, w.card = "", nil, 0
		return err
	}
	// First of all: a game from before a sleep ran on the old network, and the
	// count below would skip its last seconds.
	w.stopIfLost(w.now().Unix())
	before := w.places[router].hosts.addr()
	// Turning a tunnel on or off keeps the router, but the way to everything
	// behind it is another one.
	moved := before != route.Router || w.tunnel != route.Tunnel
	if moved {
		w.quiet, w.wasSlow = 0, false
		w.network++
	}
	// The game's seconds until now belong to the old network, and a spike in
	// them is compared with the old router.
	now := w.now().Unix()
	if moved {
		w.count(now)
		w.playing.sum.newNetwork()
		clear(w.ways)
		w.playing.wayAt = 0
	}
	if w.link != route.Link {
		w.linkBefore, w.linkSince = w.link, now
	}
	w.looked, w.link, w.tunnel = time.Now(), route.Link, route.Tunnel
	w.adapter, w.dns, w.wifi = route.Adapter, route.DNS, route.WiFi
	w.card = route.Card
	// Without a router there's nothing to keep, not even the seconds without
	// a network before it.
	if moved {
		w.noteAll(everyone) // The rest is forgotten below.
	}
	if !route.Router.IsValid() {
		w.places[router] = place{}
	} else if moved {
		w.places[router] = place{hosts: hosts{addrs: []netip.Addr{route.Router}}}
	}
	// Another router is another network, and what the old one did, or being
	// without one, says nothing about it. Kept, it would look like the
	// provider's fault: a new router without a history is good at once.
	if moved {
		for i := internet; i < len(w.places); i++ {
			w.places[i].track = track{}
		}
	}
	return nil
}

// picked is where the picked server is in places, or -1. mu must be held.
func (w *Watch) picked() int {
	return slices.IndexFunc(w.places, func(p place) bool { return p.server.ID != "" && p.server.ID == w.saved.Picked })
}

// onRoute is picked, but -1 while that server is taken off the route. mu must
// be held.
func (w *Watch) onRoute() int {
	i := w.picked()
	if i >= 0 && w.saved.OffRoute && w.playing.game != w.places[i].server.Game {
		return -1
	}
	return i
}

// verdict compares the places as they are now. mu must be held.
func (w *Watch) verdict(now int64) Verdict {
	v := blame(w.state(router, now), w.state(internet, now), w.state(w.onRoute(), now))
	if (v.Cause == Provider || v.Cause == HomeOrProvider) && w.busy(now) {
		v.Cause = LineBusy
	}
	return v
}

// state judges one place in the 30 seconds up to now. mu must be held.
func (w *Watch) state(i int, now int64) State {
	if i < 0 {
		return None
	}
	pl := &w.places[i]
	if pl.blocked {
		return None
	}
	// Without a network there's no router to find either, but that's Offline.
	if !pl.hosts.addr().IsValid() && pl.track.last == 0 {
		return None
	}
	return judge(pl.track.upTo(now, window), pl.answered)
}

// Status returns what the page shows.
func (w *Watch) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.now().Unix()
	box := func(i int) Box {
		pl := &w.places[i]
		b := Box{Server: pl.server, Address: pl.hosts.addr(), State: w.state(i, now), Numbers: Sum(pl.track.upTo(now, window)), Err: pl.err}
		if i >= firstServer {
			b.Picked, b.Minute = i == w.picked(), pl.track.upTo(w.newest(i, now), 60)
		}
		return b
	}
	s := Status{On: w.saved.On, Follow: !w.saved.NoFollow, Playing: w.playing.game}
	s.OffRoute = w.picked() >= 0 && w.onRoute() < 0
	for i := firstServer; i < len(w.places); i++ {
		b := box(i)
		s.Servers = append(s.Servers, b)
		if b.Picked {
			s.Game, s.Way = b, w.ways[b.Server.ID]
			s.Long = Sum(w.places[i].track.upTo(now, kept))
		}
	}
	if s.On {
		s.Err, s.Verdict, s.Link, s.Tunnel, s.Router, s.Internet = w.err, w.shown.shown, w.link, w.tunnel, box(router), box(internet)
		s.Adapter, s.DNS, s.WiFi = w.adapter, w.dns, w.wifi
		s.Speed, s.Busy = w.speed, w.busy(now)
		if w.nearOn == w.network && !w.tunnel {
			s.Provider = w.near.Ping()
		}
	}
	return s
}

// SetOn starts or stops the pings and saves that. Stopping forgets what was
// measured.
func (w *Watch) SetOn(on bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	next := w.saved
	next.On = on
	if err := w.save(next); err != nil {
		return err
	}
	if !on {
		if w.cancel != nil {
			w.cancel()
		}
		w.forget()
		return nil
	}
	w.err = nil
	select {
	case w.wake <- struct{}{}:
	default: // It's already waking up.
	}
	return nil
}

// SetGoogle pings Google for the internet or Cloudflare again, and saves that.
// If that one stops answering, it still goes over to the other.
func (w *Watch) SetGoogle(on bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	next := w.saved
	next.Google = on
	if err := w.save(next); err != nil {
		return err
	}
	fresh := next.internet()
	if w.places[internet].hosts.addr() == fresh.hosts.addr() {
		return nil
	}
	// The numbers of one say nothing about the other. What the old one did is
	// handed over first, and a ping still on its way is left out, see ping.
	w.count(w.now().Unix())
	w.playing.sum.otherInternet()
	w.noteAll(internet)
	w.places[internet] = fresh
	return nil
}

// SetOnRoute shows the picked game server after the internet or leaves it out,
// and saves that. It's still pinged for the list.
func (w *Watch) SetOnRoute(on bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.setOnRoute(on)
}

// setOnRoute is SetOnRoute with mu held.
func (w *Watch) setOnRoute(on bool) error {
	if w.saved.OffRoute == !on {
		return nil
	}
	next := w.saved
	next.OffRoute = !on
	if err := w.save(next); err != nil {
		return err
	}
	w.shown = steady{shown: w.verdict(w.now().Unix())} // It was about other places.
	return nil
}

// What Add says when it can't.
var (
	ErrUnknown   = errors.New("no such game server")
	ErrFull      = fmt.Errorf("only %d game servers at a time", MaxServers)
	ErrNoAddress = errors.New("couldn't look up the address of that server, try again in a minute")
)

// Add watches a game server from the catalog, and saves that. The first one
// is picked right away.
func (w *Watch) Add(id string) error {
	server, ok := w.known.Find(id)
	switch {
	case !ok:
		return ErrUnknown
	case len(server.Addresses) == 0:
		return ErrNoAddress
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if slices.Contains(w.saved.Servers, id) {
		return nil
	}
	if len(w.saved.Servers) >= MaxServers {
		return ErrFull
	}
	next := w.saved
	next.OffRoute = next.OffRoute && len(next.Servers) > 0 // The first one is shown.
	next.Servers = append(slices.Clone(next.Servers), id)
	next.Skip = slices.DeleteFunc(slices.Clone(next.Skip), func(g string) bool { return g == server.Game })
	return w.change(next, func() { w.places = append(w.places, serverPlace(server)) })
}

// Remove stops watching a game server, and saves that.
func (w *Watch) Remove(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	at := slices.Index(w.saved.Servers, id)
	if at < 0 {
		return nil
	}
	next := w.saved
	next.Servers = slices.Delete(slices.Clone(next.Servers), at, at+1)
	game := w.places[firstServer+at].server.Game
	if !slices.ContainsFunc(w.places[firstServer:], func(p place) bool { return p.server.Game == game && p.server.ID != id }) && !slices.Contains(next.Skip, game) {
		next.Skip = append(slices.Clone(next.Skip), game)
	}
	return w.change(next, func() {
		// Only this one. The others go on, and a lost ping of theirs can still
		// turn out to be the host's fault.
		w.noteAll(firstServer + at)
		if w.playing.server == id {
			// The game goes on, but these numbers don't.
			w.stopPlaying(Over)
			w.startPlaying(game, w.now().Unix())
		}
		w.places = slices.Delete(w.places, firstServer+at, firstServer+at+1)
	})
}

// change saves another list of servers. The pings start over with it, and
// what's measured so far stays. mu must be held.
func (w *Watch) change(next settings, places func()) error {
	before := w.saved.Picked
	next.fixPick()
	if err := w.save(next); err != nil {
		return err
	}
	if w.cancel != nil {
		w.cancel()
	}
	places()
	if next.Picked != before {
		w.shown = steady{shown: w.verdict(w.now().Unix())} // It was about another server.
	}
	return nil
}

// Pick makes a server the one the headline is about, and saves that. It also
// puts it on the route.
func (w *Watch) Pick(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.Contains(w.saved.Servers, id) {
		return ErrUnknown
	}
	if err := w.pick(id); err != nil {
		return err
	}
	return w.setOnRoute(true)
}

// pick is Pick for a server that's in the list. mu must be held.
func (w *Watch) pick(id string) error {
	next := w.saved
	next.Picked = id
	if s, ok := w.known.Find(id); ok {
		if id == w.saved.Picked && w.saved.Last[s.Game] == id {
			return nil
		}
		next.remember(s.Game, id)
	}
	again := id == w.saved.Picked
	if err := w.save(next); err != nil {
		return err
	}
	if !again {
		w.shown = steady{shown: w.verdict(w.now().Unix())} // It was about another server.
	}
	return nil
}

// save keeps next, unless it can't be written. mu must be held.
func (w *Watch) save(next settings) error {
	data, err := json.Marshal(next)
	if err == nil {
		err = files.Replace(w.path, data)
	}
	if err != nil {
		return fmt.Errorf("save connection settings: %w", err)
	}
	w.saved = next
	return nil
}
