package connection

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

// This file finds detours: a provider that sends the traffic to a city the
// long way around. How far away a city is, nobody has to know for that. If
// another server in the same city answers a lot faster, there's a shorter way.

const (
	// detourBy and detourShare are how much slower than the other server it
	// has to be, both of them. From India, servers in the same city were
	// within 12 ms nearby, and up to 10% on the other side of the world.
	detourBy    = 25 * time.Millisecond
	detourShare = 0.2

	wayPings = 5
	wayEvery = 200 * time.Millisecond
	// wayCompare is how many other servers of the city are asked.
	wayCompare = 3
	// maxRouters is where a trace gives up. Most ways are under 20.
	maxRouters = 30
	// atATime is how many routers are asked in a second, wayRounds how often
	// one that stays silent is.
	atATime   = 10
	wayRounds = 2
	wayFor    = 25 * time.Second
	// moreProbes is how often a router that answered is asked again, only with
	// the button. It answers when it has time, so the fastest one counts.
	moreProbes = 2
	// wayAgain is how many seconds pass until a spike has the way checked again.
	wayAgain = 600
)

// Way is how the traffic to a server gets there.
type Way struct {
	Server  servers.Server
	Address netip.Addr
	Checked time.Time
	Ping    time.Duration // The best of a few, 0 if none came back.

	// Near is the fastest other server in the same city, empty if there's none
	// or none answered.
	Near        servers.Server
	NearAddress netip.Addr
	NearPing    time.Duration

	Routers []Router // From the one at home to the last one before the server.
	Arrived bool     // The trace got to the server.
}

// Router is one on the way. Without an answer it's empty, many never do.
type Router struct {
	Address netip.Addr    `json:"address,omitzero"`
	Ping    time.Duration `json:"ping,omitzero"`
}

// Detour says if there's a much shorter way to the same city.
func (w Way) Detour() bool {
	extra := w.Ping - w.NearPing
	return w.Ping > 0 && w.NearPing > 0 && extra >= detourBy && float64(extra) >= detourShare*float64(w.NearPing)
}

// Detour is what a session remembers about one. Up to version 0.8 that was
// only the two pings. It has the routers and not their cities: those are looked
// up when someone opens the page.
type Detour struct {
	Ping     time.Duration `json:"ping,omitzero"`      // 0 if there was none.
	NearPing time.Duration `json:"near_ping,omitzero"` // What another server in the same city had.

	At          time.Time  `json:"at,omitzero"`
	Address     netip.Addr `json:"address,omitzero"`
	NearAddress netip.Addr `json:"near_address,omitzero"`
	Routers     []Router   `json:"routers,omitempty"`
	Arrived     bool       `json:"arrived,omitzero"`
	Tunnel      bool       `json:"tunnel,omitzero"` // It was the route of a VPN.
}

// ErrNotWatched means the server isn't in the list anymore.
var ErrNotWatched = errors.New("this server isn't being measured")

// CheckWay looks for a detour to a server in the list and remembers the
// result. It takes about 10 seconds, and up to 25 if little answers. Only a
// full one sends more than it needs for a detour: the others start by
// themselves, maybe while someone plays.
func (w *Watch) CheckWay(ctx context.Context, id string, full bool) error {
	select {
	case w.trying <- struct{}{}: // The checkup fills the line, that would look like a detour.
		defer func() { <-w.trying }()
	default:
		return ErrBusy
	}
	w.mu.Lock()
	i := slices.IndexFunc(w.places, func(p place) bool { return id != "" && p.server.ID == id })
	if i < 0 || !w.saved.On {
		w.mu.Unlock()
		return ErrNotWatched
	}
	way := Way{Server: w.places[i].server, Address: w.places[i].hosts.addr()}
	network := w.network
	var normal []time.Duration
	for n, p := range w.places { // Two games can share a server.
		if p.hosts.addr() == way.Address {
			normal = append(normal, time.Duration(n)*time.Second/time.Duration(len(w.places)))
		}
	}
	w.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, wayFor)
	defer cancel()
	// One after the other, or they'd take answers from each other.
	err := w.compare(ctx, &way)
	if err == nil {
		way.Routers, way.Arrived, err = w.trace(ctx, way.Address, quietPart(normal), way.Ping > 0)
	}
	if err := cmp.Or(err, ctx.Err()); err != nil {
		return err
	}
	if full {
		if err := w.probeAgain(ctx, way.Address, way.Routers); err != nil {
			return err
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if network != w.network || !slices.ContainsFunc(w.places, func(p place) bool { return p.server.ID == id }) {
		return ErrNotWatched // Another network by now, or the server is gone.
	}
	way.Checked = w.now()
	w.ways[id] = way
	if way.Detour() && w.playing.server == id {
		w.playing.detour = Detour{Ping: way.Ping, NearPing: way.NearPing, At: way.Checked, Address: way.Address, NearAddress: way.NearAddress,
			Routers: way.Routers, Arrived: way.Arrived, Tunnel: w.tunnel}
	}
	return nil
}

// compare fills in the pings to the server and to the nearest other one in the
// same city.
func (w *Watch) compare(ctx context.Context, way *Way) error {
	addrs := []netip.Addr{way.Address}
	others := []servers.Server{way.Server}
	for _, s := range w.known.List() {
		if s.City != way.Server.City || len(s.Addresses) == 0 || slices.ContainsFunc(s.Addresses, func(a netip.Addr) bool { return slices.Contains(addrs, a) }) ||
			slices.Contains(way.Server.Addresses, s.Addresses[0]) {
			continue // Valve's games share their servers.
		}
		if addrs, others = append(addrs, s.Addresses[0]), append(others, s); len(addrs) > wayCompare {
			break
		}
	}
	best, errs := make([]time.Duration, len(addrs)), make([]error, len(addrs))
	var wg sync.WaitGroup
	for i, addr := range addrs {
		wg.Go(func() {
			p, err := w.open()
			if err != nil {
				errs[i] = err
				return
			}
			defer p.Close()
			for n := range wayPings {
				if i > 0 && n == 2 && best[i] == 0 {
					return // The rest needs the time. Without the server itself there's no search.
				}
				r, err := w.asking.ping(p, addr)
				if err == nil && (best[i] == 0 || r.RTT < best[i]) {
					best[i] = r.RTT
				}
				if !sleep(ctx, wayEvery) {
					return
				}
			}
		})
	}
	wg.Wait()
	way.Ping = best[0]
	for i, rtt := range best[1:] {
		if rtt > 0 && (way.NearPing == 0 || rtt < way.NearPing) {
			way.Near, way.NearAddress, way.NearPing = others[i+1], addrs[i+1], rtt
		}
	}
	return errors.Join(errs...)
}

// quietPart is the middle of the longest time in a second without a normal
// ping. Two at once to the same address lose an answer, and that would look
// like a lost ping. pings is when they leave.
func quietPart(pings []time.Duration) time.Duration {
	slices.Sort(pings)
	next := append(pings[1:len(pings):len(pings)], pings[0]+time.Second)
	var longest, middle time.Duration
	for i, at := range pings {
		if gap := next[i] - at; gap > longest {
			longest, middle = gap, at+gap/2
		}
	}
	return middle
}

// distance is how many routers there are before addr, and false if that can't be
// found out. Every packet has a number that each router lowers by one, and the
// one where it gets to 0 answers instead of the server.
//
// One packet at a time, in the quiet part of the second: one that gets to the
// server can take away the answer of a normal ping. That's why it halves the
// range each time, and doesn't try all numbers.
func (w *Watch) distance(ctx context.Context, p pinger, addr netip.Addr, quiet time.Duration) (int, bool, error) {
	// arrives says if a packet gets past that many routers.
	arrives := func(routers int) (bool, error) {
		at := w.now().Add(-quiet)
		if !sleep(ctx, at.Truncate(time.Second).Add(time.Second).Sub(at)) {
			return false, ctx.Err()
		}
		r, err := p.PingRouter(addr, uint8(routers+1), answerWithin)
		if err != nil && !errors.Is(err, ping.ErrNoAnswer) && !errors.Is(err, ping.ErrNoNetwork) {
			return false, err
		}
		return err == nil && r.From == addr, nil
	}
	high, arrived := maxRouters, false
	for {
		for low := 0; low < high; {
			middle := (low + high) / 2
			yes, err := arrives(middle)
			switch {
			case err != nil:
				return 0, false, err
			case yes:
				high, arrived = middle, true
			default:
				low = middle + 1
			}
		}
		if high == 0 {
			return high, arrived, nil
		}
		// A lost answer looks like the server is further away. Then one router
		// less is enough too.
		yes, err := arrives(high - 1)
		if err != nil || !yes {
			return high, arrived, err
		}
		high, arrived = high-1, true
	}
}

// trace asks the routers before addr who they are.
func (w *Watch) trace(ctx context.Context, addr netip.Addr, quiet time.Duration, answers bool) (routers []Router, arrived bool, err error) {
	pingers := make([]pinger, atATime)
	for i := range pingers {
		p, err := w.open()
		if err != nil {
			return nil, false, err
		}
		defer p.Close()
		pingers[i] = p
	}
	end := maxRouters
	if answers {
		if end, arrived, err = w.distance(ctx, pingers[0], addr, quiet); err != nil {
			return nil, false, err
		}
	}
	found := make([]Router, end)
	for range wayRounds {
		var silent []int
		for n, r := range found {
			if !r.Address.IsValid() {
				silent = append(silent, n)
			}
		}
		for list := range slices.Chunk(silent, atATime) {
			errs := make([]error, len(list))
			var wg sync.WaitGroup
			for i, n := range list {
				wg.Go(func() {
					time.Sleep(time.Duration(i) * 10 * time.Millisecond) // Not as a burst.
					r, err := pingers[i].PingRouter(addr, uint8(n+1), answerWithin)
					switch {
					case err == nil:
						found[n] = Router{Address: r.From, Ping: r.RTT}
					case err != nil && !errors.Is(err, ping.ErrNoAnswer) && !errors.Is(err, ping.ErrNoNetwork):
						errs[i] = err
					}
				})
			}
			wg.Wait()
			if err := cmp.Or(errors.Join(errs...), ctx.Err()); err != nil {
				return nil, false, err
			}
			// Two lost answers can still make it too far.
			if n := slices.IndexFunc(found, func(r Router) bool { return r.Address == addr }); n >= 0 {
				end = n
				found = found[:end]
				break
			}
		}
	}
	for !arrived && end > 0 && !found[end-1].Address.IsValid() {
		end-- // Nobody knows how many silent ones there are.
	}
	return found[:end], arrived, nil
}

// probeAgain asks the routers that answered a few more times and keeps the
// fastest ping of each. If time runs out, the ones it has are good enough.
func (w *Watch) probeAgain(ctx context.Context, addr netip.Addr, routers []Router) error {
	for range moreProbes {
		for first := 0; first < len(routers); first += atATime {
			list := routers[first:min(first+atATime, len(routers))]
			errs := make([]error, len(list))
			var wg sync.WaitGroup
			for i := range list {
				if r := &list[i]; r.Address.IsValid() {
					wg.Go(func() { errs[i] = w.probeOnce(addr, first+i, time.Duration(i)*10*time.Millisecond, r) })
				}
			}
			wg.Wait()
			if err := errors.Join(errs...); err != nil || ctx.Err() != nil {
				return err
			}
		}
	}
	return nil
}

func (w *Watch) probeOnce(addr netip.Addr, n int, after time.Duration, router *Router) error {
	p, err := w.open()
	if err != nil {
		return err
	}
	defer p.Close()
	time.Sleep(after) // Not as a burst.
	r, err := p.PingRouter(addr, uint8(n+1), answerWithin)
	if err != nil && !errors.Is(err, ping.ErrNoAnswer) && !errors.Is(err, ping.ErrNoNetwork) {
		return err
	}
	// Providers spread the traffic, so this time it can be the one next to it.
	if err == nil && r.From == router.Address {
		router.Ping = min(router.Ping, r.RTT)
	}
	return nil
}

// wayDue returns the server of the game that runs now if it's time to check
// the way to it: once per session, and again after new spikes.
func (w *Watch) wayDue() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, now := &w.playing, w.now().Unix()
	if p.server == "" || p.wayAt != 0 && (now-p.wayAt < wayAgain || p.sum.spikes == p.waySpikes) {
		return ""
	}
	p.wayAt, p.waySpikes = now, p.sum.spikes
	return p.server
}

// checkWayOf checks the way to the server of the game that runs.
func (w *Watch) checkWayOf(ctx context.Context, id string) {
	err := w.CheckWay(ctx, id, false)
	switch {
	case err == nil:
	case ctx.Err() != nil, errors.Is(err, ErrBusy), errors.Is(err, ErrNotWatched):
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.playing.server == id {
			w.playing.wayAt = 0 // It didn't get to it, so the next look tries again.
		}
	default:
		slog.Warn("check the way to a game server", "server", id, "err", err)
	}
}
