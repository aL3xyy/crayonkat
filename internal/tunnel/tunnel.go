// Package tunnel sends the traffic of this PC through Cloudflare's free WARP
// network, the way their own app does. It's WireGuard underneath.
//
// For the whole PC that needs a network adapter and routes, and so admin
// rights. A second copy of CrayonKat does that part, like for Net Fusion, and
// puts everything back when it ends. The local proxy needs none of it.
package tunnel

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// HelperFlag comes before the helper's one argument.
const HelperFlag = "-tunnel-helper"

// Mode is what goes through the tunnel.
type Mode string

const (
	AllUDP      Mode = "all-udp"   // Everything, and DNS as it is: the tunnel hides it.
	AllTLS      Mode = "all-tls"   // Everything, and DNS encrypted once more.
	AllHTTPS    Mode = "all-https" // The same another way.
	TrafficOnly Mode = "traffic"   // The DNS stays what it was.
	Proxy       Mode = "proxy"     // Only programs that are told to use it.
)

// Modes are all of them, in the order of the page.
var Modes = []Mode{AllUDP, AllTLS, AllHTTPS, TrafficOnly, Proxy}

// ProxyAddr is where the local proxy listens, the same as in the WARP app.
const ProxyAddr = "127.0.0.1:40000"

// State is what the tunnel does right now.
type State string

const (
	Off        State = "off"
	Connecting State = "connecting" // Windows may ask meanwhile.
	On         State = "on"
	Stopping   State = "stopping"
)

var (
	// ErrTerms means nobody said yes to Cloudflare's terms yet.
	ErrTerms = errors.New("read what this does first, then turn it on")
	// ErrDeclined means someone clicked No when Windows asked.
	ErrDeclined = errors.New("windows needs your permission to change where traffic goes. Choose the mode again and click Yes")
	// ErrVPN means a VPN has the traffic already.
	ErrVPN = errors.New("a VPN is on already. Turn it off first, then choose this mode again")
	// ErrBusy means it does something else already.
	ErrBusy = errors.New("CrayonKat is still working on the last change. Try again in a moment")

	errNoMode     = errors.New("no such mode")
	errRefused    = errors.New("cloudflare didn't give this PC an account. Try again in a few minutes")
	errNoAnswer   = errors.New("cloudflare didn't answer. This network may block it, so nothing was changed")
	errOnly6      = errors.New("this network only has IPv6, and the connection to Cloudflare needs IPv4. Nothing was changed")
	errNoInternet = errors.New("no website opened through Cloudflare, so this mode was turned off")
	errStopped    = errors.New("the connection to Cloudflare stopped. Your normal connection is back")
)

// Status is what the page shows.
type Status struct {
	State    State
	Mode     Mode // Empty when it's off.
	Accepted bool // Cloudflare's terms.
	Quiet    bool // It's on, but Cloudflare doesn't answer.
	Err      error
}

// running is a tunnel that's on.
type running interface {
	SetMode(Mode) error // Between the ones for the whole PC.
	Quiet() bool
	Close() // Waits until everything is back.
}

// life is if a tunnel still runs. It can end before anyone looks.
type life struct{ over bool }

// system is what differs between Windows and tests.
type system struct {
	register func(context.Context) (account, error)
	known    func(context.Context, account) bool // False if Cloudflare deleted it.
	// all starts the tunnel for the whole PC, and proxy the local one. end runs if
	// it stops by itself.
	all, proxy func(ctx context.Context, a account, m Mode, end func(error)) (running, error)
	check      func(context.Context) error // If websites open through it.
	vpn        func() bool
	// only6 is true on a network without IPv4.
	only6 func() bool
}

// Switch turns the tunnel on and off. Make one with New.
type Switch struct {
	sys      system
	path     string
	ctx      context.Context
	refuse   func() error
	onSwitch func()
	changes  sync.WaitGroup

	mu     sync.Mutex
	acc    account
	state  State
	mode   Mode
	err    error
	run    running
	life   *life              // Of run.
	cancel context.CancelFunc // Ends the change that's going on.
	last   chan struct{}      // Closed when the last change is done.
}

func newSwitch(ctx context.Context, path string, sys system) *Switch {
	done := make(chan struct{})
	close(done)
	return &Switch{sys: sys, path: path, ctx: ctx, acc: load(path), state: Off, last: done, cancel: func() {},
		refuse: func() error { return nil }, onSwitch: func() {}}
}

// Refuse sets what else can speak against turning it on. Call it before
// anything else.
func (s *Switch) Refuse(why func() error) { s.refuse = why }

// OnSwitch sets what runs around every moment the network is gone. Call it
// before anything else.
func (s *Switch) OnSwitch(fn func()) { s.onSwitch = fn }

// Status is for the page.
func (s *Switch) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{State: s.state, Mode: s.mode, Accepted: !s.acc.Accepted.IsZero(), Err: s.err}
	st.Quiet = s.state == On && s.run.Quiet()
	return st
}

// wholePC is true for the modes that move where Windows sends traffic.
func (m Mode) wholePC() bool { return m != "" && m != Proxy }

// SetMode turns it on in this mode. accept is a yes to Cloudflare's terms, which
// is needed once. It goes on after it returned, and Status tells how.
func (s *Switch) SetMode(m Mode, accept bool) error {
	if !slices.Contains(Modes, m) {
		return errNoMode
	}
	s.mu.Lock()
	now := s.mode
	s.mu.Unlock()
	if m != now && s.sys.only6() {
		return errOnly6
	}
	if m.wholePC() && !now.wholePC() {
		if err := s.refuse(); err != nil {
			return err
		}
		if s.sys.vpn() {
			return ErrVPN
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.ctx.Err() != nil:
		return s.ctx.Err()
	case s.state == Connecting || s.state == Stopping || s.mode != now:
		return ErrBusy
	case s.state == On && s.mode == m:
		return nil
	case s.acc.Accepted.IsZero() && !accept:
		return ErrTerms
	}
	if s.acc.Accepted.IsZero() {
		s.acc.Accepted = time.Now().UTC()
	}
	s.state, s.mode, s.err = Connecting, m, nil
	s.begin(func(ctx context.Context) error { return s.change(ctx, now, m) }, On)
	return nil
}

// begin runs one change after the last one. Needs s.mu.
func (s *Switch) begin(do func(context.Context) error, then State) {
	ctx, cancel := context.WithCancel(s.ctx)
	before, done := s.last, make(chan struct{})
	s.cancel, s.last = cancel, done
	s.changes.Go(func() {
		defer close(done)
		defer cancel()
		<-before
		s.onSwitch()
		err := do(ctx)
		s.onSwitch() // Again: on a slow computer the network only changed just now.
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.last != done { // Something newer takes over.
			return
		}
		if s.run != nil && s.life.over {
			s.run, err = nil, errStopped
		}
		s.state, s.err = then, err
		if s.run == nil {
			s.state, s.mode = Off, ""
		}
	})
}

// change goes from one mode to another. Without a way to the internet it turns
// everything off again.
func (s *Switch) change(ctx context.Context, from, to Mode) error {
	err := s.switchTo(ctx, from, to)
	if err == nil && to.wholePC() {
		if bad := s.checkIt(ctx); bad != nil {
			slog.Warn("the tunnel lets nothing through", "err", bad)
			err = errNoInternet
		}
	}
	if err != nil {
		slog.Warn("turn on the tunnel", "mode", to, "err", err)
		s.closeRun()
		return err
	}
	slog.Info("the tunnel is on", "mode", to)
	return nil
}

// checkIt also says all the time that the network is changing. Pings that get
// lost here are no outage of the provider.
func (s *Switch) checkIt(ctx context.Context) error {
	s.onSwitch()
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				s.onSwitch()
			}
		}
	})
	defer wg.Wait()
	defer close(done)
	return s.sys.check(ctx)
}

func (s *Switch) switchTo(ctx context.Context, from, to Mode) error {
	s.mu.Lock()
	run, acc := s.run, s.acc
	s.mu.Unlock()
	if run != nil && from.wholePC() && to.wholePC() {
		return run.SetMode(to)
	}
	s.closeRun()
	if acc.ID == "" {
		fresh, err := s.sys.register(ctx)
		if err != nil {
			return err
		}
		fresh.Accepted = acc.Accepted
		acc = fresh
		s.keep(acc)
	}
	start := s.sys.all
	if to == Proxy {
		start = s.sys.proxy
	}
	l := &life{}
	run, err := start(ctx, acc, to, func(why error) { s.ended(l, why) })
	if errors.Is(err, errNoAnswer) && !s.sys.known(ctx, acc) {
		s.keep(account{Accepted: acc.Accepted}) // The next try gets a new one.
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.run, s.life = run, l
	s.mu.Unlock()
	return nil
}

// ended is for a tunnel that stopped without being told to.
func (s *Switch) ended(l *life, why error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l.over = true
	if s.run == nil || s.life != l || s.state != On {
		return // While it changes, the end of the change looks.
	}
	if why == nil {
		why = errStopped
	}
	slog.Error("the tunnel ended by itself", "err", why)
	s.run, s.state, s.mode, s.err = nil, Off, "", why
}

func (s *Switch) closeRun() {
	s.mu.Lock()
	run := s.run
	s.run = nil
	s.mu.Unlock()
	if run != nil {
		run.Close()
	}
}

func (s *Switch) keep(a account) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acc = a
	if err := a.save(s.path); err != nil {
		slog.Warn("save the account for the tunnel", "err", err)
	}
}

// Forget drops the last error, for when someone went on with something else.
func (s *Switch) Forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = nil
}

// Stop turns it off, also in the middle of a start. then runs once the normal
// connection is back, and Status has its error.
func (s *Switch) Stop(then func() error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == Stopping {
		return
	}
	s.cancel()
	s.state, s.err = Stopping, nil
	s.begin(func(context.Context) error {
		s.closeRun()
		slog.Info("the tunnel is off")
		if then == nil {
			return nil
		}
		return then()
	}, Off)
}

// Close turns it off and waits until the traffic goes the normal way again.
func (s *Switch) Close() {
	s.Stop(nil)
	s.changes.Wait()
}
