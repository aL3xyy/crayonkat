package connection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
	"github.com/aL3xyy/crayonkat/internal/ping"
)

const (
	// answerWithin is how long a ping waits. For a game, a later answer is
	// as good as none.
	answerWithin = time.Second
	// lookAgain is how often the router is looked up. Laptops change networks.
	lookAgain = 10 * time.Second
)

// internetHosts are Cloudflare and Google. If one stops and the other still
// answers, the host has the problem and not the connection.
var internetHosts = [2]netip.Addr{
	netip.AddrFrom4([4]byte{1, 1, 1, 1}),
	netip.AddrFrom4([4]byte{8, 8, 8, 8}),
}

// The places, in the order packets pass them.
const (
	router = iota
	internet
	game
	places
)

type pinger interface {
	Ping(netip.Addr, time.Duration) (ping.Reply, error)
	Close()
}

type settings struct {
	On   bool         `json:"on,omitzero"`
	Game gameSettings `json:"game,omitzero"`
}

type gameSettings struct {
	Name    string     `json:"name"`
	Address netip.Addr `json:"address"`
}

// place is one of the three, and what's known about it.
type place struct {
	addr     netip.Addr // Not valid if there's no such place.
	track    track
	answered bool  // Since this address was picked.
	err      error // A mistake of ours in the last ping, not a lost one.
}

// Watch pings the three places once a second while it's on. It starts off:
// nobody should find out by accident that it sends something to Cloudflare
// every second.
type Watch struct {
	path  string // Where the switch and the game are saved.
	open  func() (pinger, error)
	route func() (ping.Route, error)
	now   func() time.Time
	wake  chan struct{} // Turned on.

	mu     sync.Mutex
	saved  settings
	cancel context.CancelFunc // Ends the pings that run now.
	places [places]place
	looked time.Time // When the router was last looked up.
	link   ping.Link
	hosts  hosts
	shown  steady
	err    error // Why it can't ping at all.
}

// Status is what the page shows.
type Status struct {
	On       bool
	Err      error // Why it can't ping at all, though it's on.
	Verdict  Verdict
	Link     ping.Link // WiFi or cable, "" if it can't tell.
	Router   Box
	Internet Box
	Game     Box
}

// Box is one place, summed up over the last 30 seconds.
type Box struct {
	Name    string     // Only a game server has one.
	Address netip.Addr // Not valid if there's no such place.
	State   State
	Numbers Numbers
	Err     error // Why the last ping couldn't be sent. Our mistake, not the connection's.
}

// New returns a watch with its settings saved at path. A missing file means
// off, and so does a broken one.
func New(path string) *Watch {
	w := &Watch{
		path:  path,
		open:  func() (pinger, error) { return ping.New() },
		route: func() (ping.Route, error) { return ping.RouteTo(internetHosts[0]) },
		now:   time.Now,
		wake:  make(chan struct{}, 1),
	}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &w.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.saved = settings{}
		slog.Warn("connection settings unreadable, leaving it off", "file", path, "err", err)
	}
	w.forget()
	return w
}

// forget starts over with nothing measured. mu must be held.
func (w *Watch) forget() {
	w.looked, w.link, w.hosts, w.shown, w.err = time.Time{}, "", hosts{}, steady{}, nil
	w.places = [places]place{
		// These hosts are known to answer pings. If they don't, it's never
		// because they ignore them.
		internet: {addr: w.hosts.addr(), answered: true},
		game:     {addr: w.saved.Game.Address},
	}
}

// Run pings while it's on, until ctx is done.
func (w *Watch) Run(ctx context.Context) {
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
			continue // Turned off, or on again meanwhile.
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
	var pingers [places]pinger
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
	for i := range places {
		wg.Go(func() {
			// Spread over the second, so they don't leave as a burst.
			eachSecond(ctx, w.now, time.Duration(i)*time.Second/places, func(second int64) {
				w.ping(ctx, i, pingers[i], second)
			})
		})
	}
	wg.Go(func() {
		eachSecond(ctx, w.now, 0, func(second int64) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if ctx.Err() == nil {
				w.shown.next(blame(w.state(router, second), w.state(internet, second), w.state(game, second)))
			}
		})
	})
	return nil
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

// ping sends one ping to a place and writes down what came of it.
func (w *Watch) ping(ctx context.Context, i int, p pinger, second int64) {
	var err error
	if i == router {
		err = w.findRouter(ctx)
	}
	w.mu.Lock()
	addr, stopped := w.places[i].addr, ctx.Err() != nil
	w.mu.Unlock()
	if stopped || err == nil && !addr.IsValid() {
		return // Turned off a moment ago, or there's no such place right now.
	}
	var reply ping.Reply
	if err == nil {
		reply, err = p.Ping(addr, answerWithin)
	}
	result := NotMeasured
	switch {
	case err == nil:
		result = took(reply.RTT)
	case errors.Is(err, ping.ErrNoAnswer):
		result, err = Lost, nil
	case errors.Is(err, ping.ErrNoNetwork):
		result, err = NoNetwork, nil
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	pl := &w.places[i]
	// Turned off, or another server was picked, while this one was on its way.
	if ctx.Err() != nil || addr != pl.addr {
		return
	}
	if err != nil && pl.err == nil { // Once, not every second.
		slog.Warn("ping failed", "address", addr, "err", err)
	}
	pl.err = err
	pl.track.put(second, result)
	if _, ok := result.rtt(); ok {
		pl.answered = true
	}
	if i == internet {
		for _, s := range w.hosts.heard(second, result) {
			pl.track.erase(s)
		}
		pl.addr = w.hosts.addr() // Still the same place, so it keeps its history.
	}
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
		return err
	}
	w.looked, w.link = time.Now(), route.Link
	// Without a router there's nothing to keep, not even the seconds without
	// a network before it.
	before := w.places[router].addr
	if !route.Router.IsValid() || before != route.Router {
		w.places[router] = place{addr: route.Router}
	}
	// Another router is another network, and what the old one did, or being
	// without one, says nothing about it. Kept, it would look like the
	// provider's fault: a new router without a history is good at once.
	if before != route.Router {
		w.places[internet].track = track{}
		w.places[game].track = track{}
	}
	return nil
}

// state judges one place in the 30 seconds up to now. mu must be held.
func (w *Watch) state(i int, now int64) State {
	pl := &w.places[i]
	// Without a network there's no router to find either, but that's Offline.
	if !pl.addr.IsValid() && pl.track.last == 0 {
		return None
	}
	return judge(pl.track.upTo(now, window), pl.answered)
}

// Status returns what the page shows.
func (w *Watch) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.saved.On {
		return Status{Game: Box{Name: w.saved.Game.Name, Address: w.saved.Game.Address}}
	}
	now := w.now().Unix()
	box := func(i int) Box {
		pl := &w.places[i]
		return Box{Address: pl.addr, State: w.state(i, now), Numbers: sum(pl.track.upTo(now, window)), Err: pl.err}
	}
	s := Status{On: true, Err: w.err, Verdict: w.shown.shown, Link: w.link, Router: box(router), Internet: box(internet), Game: box(game)}
	s.Game.Name = w.saved.Game.Name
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

// SetGame picks the game server and saves it. An address that isn't valid
// means none.
func (w *Watch) SetGame(name string, addr netip.Addr) error {
	addr = addr.Unmap()
	if addr.IsValid() && !addr.Is4() {
		return fmt.Errorf("game server %v: only IPv4 works", addr)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	next := w.saved
	next.Game = gameSettings{Name: name, Address: addr}
	if err := w.save(next); err != nil {
		return err
	}
	if w.places[game].addr != addr {
		w.places[game] = place{addr: addr}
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
