package connection

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
)

const (
	placePings = 20
	placeEvery = 200 * time.Millisecond

	// Filling the line. The start doesn't count: TCP needs a moment to get up
	// to speed.
	busyPings  = 20
	busyEvery  = 150 * time.Millisecond
	busyWarmUp = 1500 * time.Millisecond
	busyFor    = 6500 * time.Millisecond
	busyWithin = 2 * time.Second // How long a ping waits then.
	// busyMost ends it early on a fast line, so it doesn't use gigabytes.
	busyMost = 500_000_000
	// busyEnough is how many pings it takes for a grade.
	busyEnough = 3
	// calmDown is the pause before the other direction. What still waits in
	// the router has to leave first.
	calmDown = time.Second

	lookUpWithin = 1500 * time.Millisecond
)

// Checkup is what a look at the whole connection found, from near to far.
type Checkup struct {
	Link     ping.Link
	Speed    uint64 // Bits per second between this computer and the router. 0 if unknown.
	Router   Box    // Its state is None if there's none.
	Internet Box
	// How long it takes to look up a name, with the DNS server this computer
	// uses and with Cloudflare's. 0 if it didn't answer.
	DNS, OtherDNS time.Duration
	Busy          Busy
	BusyErr       error // Why there's no Busy.
}

// Busy is what a full line does to the ping. Routers let packets queue up,
// and a game's packets wait behind a download. That's called bufferbloat.
type Busy struct {
	Idle     time.Duration // The usual ping, without traffic.
	Down, Up Loaded
}

// Loaded is the ping while the line is full in one direction.
type Loaded struct {
	Ping  time.Duration // The usual one. A lost ping counts as a very slow one.
	Speed float64       // Bits per second.
}

// Grade is A to F, by how much the ping goes up in the worse direction.
func (b Busy) Grade() string {
	switch up := max(b.Down.Ping, b.Up.Ping) - b.Idle; {
	case up < 30*time.Millisecond:
		return "A"
	case up < 60*time.Millisecond:
		return "B"
	case up < 200*time.Millisecond:
		return "C"
	case up < 400*time.Millisecond:
		return "D"
	}
	return "F"
}

// What the busy line test says when there's no result.
var (
	ErrNotAsked = errors.New("not asked for")
	ErrNoLoad   = errors.New("couldn't fill the line")
	ErrShaky    = errors.New("too many lost pings without traffic already")
	ErrTooFast  = errors.New("the data limit was used up before there was a result")
)

// Step is a part of the checkup, for showing how far it is.
type Step string

const (
	StepPing Step = "ping"
	StepDNS  Step = "dns"
	StepIdle Step = "idle"
	StepDown Step = "down"
	StepUp   Step = "up"
)

// Checkup looks at one part after the other, because a full line would spoil
// the rest. busy also fills the line, which takes a lot of data. step hears
// about every part when it starts.
func (w *Watch) Checkup(ctx context.Context, busy bool, step func(Step)) (Checkup, error) {
	wait, cancel := context.WithTimeout(ctx, tryWait)
	defer cancel()
	select {
	case w.trying <- struct{}{}:
		defer func() { <-w.trying }()
	case <-wait.Done():
		return Checkup{}, cmp.Or(ctx.Err(), ErrBusy)
	}
	step(StepPing)
	route, err := w.route()
	if err != nil && !errors.Is(err, ping.ErrNoNetwork) {
		return Checkup{}, err
	}
	c := Checkup{Link: route.Link, Speed: route.Speed}
	var host netip.Addr
	var wg sync.WaitGroup
	var errs [2]error
	wg.Go(func() { c.Router, errs[0] = w.checkPlace(ctx, []netip.Addr{route.Router}) })
	wg.Go(func() { c.Internet, errs[1] = w.checkPlace(ctx, internetHosts) })
	wg.Wait()
	if err := cmp.Or(ctx.Err(), errors.Join(errs[:]...)); err != nil {
		return Checkup{}, err
	}
	// A VPN that blocks the home network refuses every ping to the router,
	// while the internet answers through it. See homeBlocked.
	if route.Tunnel && c.Router.State == Offline && c.Internet.Numbers.Average > 0 {
		c.Router = Box{State: None}
	}
	host = c.Internet.Address

	step(StepDNS)
	c.DNS, c.OtherDNS = w.checkDNS(ctx)

	switch {
	case !busy:
		c.BusyErr = ErrNotAsked
	case c.Internet.Numbers.Average == 0:
		c.BusyErr = ErrNoneAnswered
	case c.Internet.Numbers.Lost >= badLost:
		c.BusyErr = ErrShaky // A grade would say nothing, and lost pings take long.
	default:
		c.Busy, c.BusyErr = w.checkBusy(ctx, host, step)
	}
	return c, ctx.Err()
}

// checkPlace pings a place 20 times, at the first address that answers.
func (w *Watch) checkPlace(ctx context.Context, addrs []netip.Addr) (Box, error) {
	if !addrs[0].IsValid() {
		return Box{State: None}, nil
	}
	p, err := w.open()
	if err != nil {
		return Box{}, err
	}
	defer p.Close()
	addr := addrs[0]
	for _, a := range addrs {
		if _, err := w.asking.ping(p, a); err == nil {
			addr = a
			break
		}
	}
	var pings []Ping
	answered := false
	for range placePings {
		sent := time.Now()
		one, err := outcome(w.asking.ping(p, addr))
		if err != nil {
			return Box{}, err
		}
		pings = append(pings, one)
		if _, ok := one.RTT(); ok {
			answered = true
		}
		// A silent place takes a second each time, and more of it says nothing new.
		if !answered && len(pings) >= enough || !sleep(ctx, placeEvery-time.Since(sent)) {
			break
		}
	}
	return Box{Address: addr, State: judge(pings, answered), Numbers: Sum(pings)}, nil
}

// sleep returns false if ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return ctx.Err() == nil
	}
}

// otherDNS is Cloudflare's, to compare with.
const otherDNS = "1.1.1.1:53"

// checkDNS returns 0 for a server that doesn't answer.
func (w *Watch) checkDNS(ctx context.Context) (mine, other time.Duration) {
	mine, _ = w.lookUp(ctx, "")
	other, _ = w.lookUp(ctx, otherDNS)
	return mine, other
}

// lookUpNames are asked for often, so every DNS server knows them already. It's
// about the way to the server, not about how well it searches.
var lookUpNames = []string{"www.google.com.", "www.wikipedia.org.", "github.com.", "www.cloudflare.com.", "www.microsoft.com."}

// LookUpTime is the usual time for a name. Without a server it asks the one
// this computer uses. Go's own resolver goes there every time, while Windows
// would answer from its memory.
func LookUpTime(ctx context.Context, server string) (time.Duration, error) {
	r := &net.Resolver{PreferGo: true}
	if server != "" {
		r.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server)
		}
	}
	var times []time.Duration
	var failed []error
	for _, name := range lookUpNames {
		start := time.Now()
		// Each name has its own time, so a lost packet only costs that one.
		one, cancel := context.WithTimeout(ctx, lookUpWithin)
		_, err := r.LookupNetIP(one, "ip4", name)
		cancel()
		if err == nil {
			times = append(times, time.Since(start))
			continue
		}
		if failed = append(failed, err); len(failed) == 3 && len(times) == 0 {
			break // Three in a row aren't bad luck.
		}
	}
	if len(times) == 0 {
		return 0, errors.Join(failed...)
	}
	// The clock of Windows moves in steps, and a server on this computer can
	// answer within one. 0 would mean that there was no answer.
	return max(median(times), time.Microsecond), nil
}

// median is the one in the middle. A single slow one doesn't change it.
func median(times []time.Duration) time.Duration {
	slices.Sort(times)
	return times[len(times)/2]
}

// checkBusy pings while the line is empty, then full in each direction.
func (w *Watch) checkBusy(ctx context.Context, host netip.Addr, step func(Step)) (Busy, error) {
	// The normal pings would put a spike in the chart that's only this test,
	// and they'd take answers away from this one.
	w.pause(true)
	defer w.pause(false)
	p, err := w.open()
	if err != nil {
		return Busy{}, err
	}
	defer p.Close()
	step(StepIdle)
	var idle []time.Duration
	lost := 0
	for range busyPings {
		took, err := busyPing(p, host)
		if err != nil {
			return Busy{}, err
		}
		if took >= busyWithin {
			if lost++; lost >= badLost {
				return Busy{}, ErrShaky
			}
		}
		idle = append(idle, took)
		if !sleep(ctx, busyEvery-took) {
			return Busy{}, ctx.Err()
		}
	}
	b := Busy{Idle: median(idle)}
	step(StepDown)
	if b.Down, err = w.loaded(ctx, p, host, false); err != nil {
		return Busy{}, err
	}
	if !sleep(ctx, calmDown) {
		return Busy{}, ctx.Err()
	}
	step(StepUp)
	if b.Up, err = w.loaded(ctx, p, host, true); err != nil {
		return Busy{}, err
	}
	sleep(ctx, calmDown) // Before the normal pings go on.
	return b, nil
}

func (w *Watch) pause(yes bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.paused = yes
}

// busyPing gives a lost ping the longest time. Left out, a line so full that it
// drops packets would look better than one that's only slow.
func busyPing(p pinger, host netip.Addr) (time.Duration, error) {
	r, err := p.Ping(host, busyWithin)
	if errors.Is(err, ping.ErrNoAnswer) {
		return busyWithin, nil
	}
	return r.RTT, err
}

// loaded pings while the line is full in one direction.
func (w *Watch) loaded(ctx context.Context, p pinger, host netip.Addr, up bool) (Loaded, error) {
	ctx, cancel := context.WithTimeout(ctx, busyWarmUp+busyFor)
	var (
		wg    sync.WaitGroup
		moved atomic.Int64
		ended = make(chan struct{})
		why   error     // This and end are read after ended.
		end   time.Time // When the line was free again.
	)
	defer wg.Wait()
	defer cancel()
	start := time.Now()
	wg.Go(func() {
		defer close(ended)
		why = w.fill(ctx, up, busyMost, &moved)
		end = time.Now()
	})
	isFull := func() bool {
		select {
		case <-ended:
			return false
		default:
			return ctx.Err() == nil
		}
	}
	var pings []time.Duration
	early := 0 // How many of them were in the warm-up.
	from, since := int64(0), start
	for isFull() {
		if time.Since(start) < busyWarmUp {
			early++
		} else if from == 0 {
			from, since = moved.Load(), time.Now()
		}
		took, err := busyPing(p, host)
		if err != nil {
			return Loaded{}, err
		}
		pings = append(pings, took)
		sleep(ctx, busyEvery-took)
	}
	cut := ctx.Err() == nil // It ended before its time.
	cancel()
	<-ended
	all := moved.Load()
	switch {
	case cut && all < busyMost, all == 0:
		return Loaded{}, errors.Join(ErrNoLoad, why)
	case len(pings)-early >= busyEnough:
		pings = pings[early:]
	case len(pings) >= busyEnough:
		// A line so fast that the limit came during the warm-up, or right after.
		from, since = 0, start
	default:
		return Loaded{}, ErrTooFast
	}
	return Loaded{Ping: median(pings), Speed: float64(all-from) * 8 / end.Sub(since).Seconds()}, nil
}
