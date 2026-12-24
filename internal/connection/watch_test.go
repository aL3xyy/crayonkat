package connection

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

var (
	homeRouter = netip.MustParseAddr("192.168.1.1")
	cafeRouter = netip.MustParseAddr("10.0.0.1")
	first      = netip.MustParseAddr("1.1.1.1")
	second     = netip.MustParseAddr("8.8.8.8")
	mumbai     = netip.MustParseAddr("203.0.113.7")
	mumbai2    = netip.MustParseAddr("203.0.113.8")
	singapore  = netip.MustParseAddr("203.0.113.9")
)

// fakeCatalog has three servers, one address each.
type fakeCatalog struct {
	mu        sync.Mutex
	list      []servers.Server
	refreshed int
}

func newFakeCatalog() *fakeCatalog {
	return &fakeCatalog{list: []servers.Server{
		{ID: "cs2-mumbai", Game: "CS2", City: "Mumbai", Addresses: []netip.Addr{mumbai}},
		{ID: "cs2-singapore", Game: "CS2", City: "Singapore", Addresses: []netip.Addr{singapore}},
		{ID: "no-address", Game: "Other", City: "Nowhere"},
	}}
}

func (c *fakeCatalog) Find(id string) (servers.Server, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.list {
		if s.ID == id {
			return s, true
		}
	}
	return servers.Server{}, false
}

func (c *fakeCatalog) List() []servers.Server {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.list)
}

func (c *fakeCatalog) Refresh(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refreshed++
	return nil
}

func (c *fakeCatalog) move(id string, to ...netip.Addr) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.list {
		if c.list[i].ID == id {
			c.list[i].Addresses = to
		}
	}
}

type sent struct {
	addr netip.Addr
	at   time.Time
}

// fakeNet is a network where every place answers after 20 ms, until a test
// says otherwise.
type fakeNet struct {
	mu        sync.Mutex
	router    netip.Addr
	routerErr error
	link      ping.Link           // Cable if it's empty.
	tunnel    bool                // Like the Cloudflare 1.1.1.1 app's.
	refused   map[netip.Addr]bool // A firewall refuses pings to them at once.
	dead      map[netip.Addr]bool
	err       error                        // What every ping ends with, if set.
	stuck     time.Duration                // How long the next ping hangs.
	loseFirst map[netip.Addr]bool          // The next ping to it gets lost, the ones after don't.
	far       map[netip.Addr]time.Duration // 20 ms if it's not in here.
	shaky     bool                         // Every other answer takes 80 ms longer, except from the router.
	moving    Speed                        // What the computer downloads and uploads. Known isn't used.
	sent      []sent
	onTheWay  map[netip.Addr]int
	overlaps  int  // Pings to an address that another one was on its way to.
	open      int  // Handles not closed yet.
	noPings   bool // The internet works, only without pings.
	games     []string
	way       []netip.Addr // The routers before every server. One that isn't valid stays silent.
	loseTrace int          // The server's answer to a trace that gets lost, 1 is the first.
	// routerTook is how long the answers of fifthRouter take on the way to
	// Mumbai, again and again. 1 ms if it's empty.
	routerTook []time.Duration
	routerSaid int // How many answers that were.
}

func (n *fakeNet) set(change func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	change()
}

func (n *fakeNet) Ping(addr netip.Addr, timeout time.Duration) (ping.Reply, error) {
	n.mu.Lock()
	n.sent = append(n.sent, sent{addr, time.Now()})
	dead, err, stuck := n.dead[addr] || n.loseFirst[addr], n.err, n.stuck
	if n.refused[addr] {
		err = ping.ErrNoNetwork
	}
	delete(n.loseFirst, addr)
	rtt := cmp.Or(n.far[addr], 20*time.Millisecond)
	if n.shaky && addr != n.router && time.Now().Unix()%2 == 0 {
		rtt += 80 * time.Millisecond
	}
	n.stuck = 0
	if n.onTheWay == nil {
		n.onTheWay = map[netip.Addr]int{}
	}
	if n.onTheWay[addr]++; n.onTheWay[addr] > 1 {
		n.overlaps++
		dead = true // On a real network one of the two gets lost.
	}
	n.mu.Unlock()
	defer n.set(func() { n.onTheWay[addr]-- })
	time.Sleep(stuck)
	switch {
	case err != nil:
		return ping.Reply{}, err
	case dead:
		time.Sleep(timeout)
		return ping.Reply{}, ping.ErrNoAnswer
	}
	time.Sleep(rtt)
	return ping.Reply{RTT: rtt}, nil
}

// fakeHandle notices what would crash or misbehave with a real one.
type fakeHandle struct {
	*fakeNet
	busy, closed bool
}

func (h *fakeHandle) Ping(addr netip.Addr, timeout time.Duration) (ping.Reply, error) {
	h.set(func() {
		if h.busy || h.closed {
			panic("ping on a handle that's busy or closed")
		}
		h.busy = true
	})
	defer h.set(func() { h.busy = false })
	return h.fakeNet.Ping(addr, timeout)
}

func (h *fakeHandle) PingRouter(addr netip.Addr, ttl uint8, timeout time.Duration) (ping.Reply, error) {
	h.mu.Lock()
	way := h.way
	h.mu.Unlock()
	if int(ttl) > len(way) {
		var lose bool
		h.set(func() { h.loseTrace--; lose = h.loseTrace == 0 })
		if lose {
			time.Sleep(timeout)
			return ping.Reply{}, ping.ErrNoAnswer
		}
		r, err := h.Ping(addr, timeout)
		r.From = addr
		return r, err
	}
	if from := way[ttl-1]; from.IsValid() {
		took := time.Millisecond
		h.set(func() {
			if from == fifthRouter && addr == mumbai && len(h.routerTook) > 0 {
				took = h.routerTook[h.routerSaid%len(h.routerTook)]
				h.routerSaid++
			}
		})
		time.Sleep(took)
		return ping.Reply{From: from, RTT: took}, nil
	}
	time.Sleep(timeout)
	return ping.Reply{}, ping.ErrNoAnswer
}

func (h *fakeHandle) Close() {
	h.set(func() {
		if h.busy || h.closed {
			panic("closed a handle that's busy or closed already")
		}
		h.closed = true
		h.open--
	})
}

// count is how many pings went to addr so far.
func (n *fakeNet) count(addr netip.Addr) (c int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, s := range n.sent {
		if s.addr == addr {
			c++
		}
	}
	return c
}

func newTestWatch(t *testing.T, n *fakeNet) *Watch {
	t.Helper()
	w := New(filepath.Join(t.TempDir(), "connection.json"), newFakeCatalog())
	w.open = func() (pinger, error) {
		n.set(func() { n.open++ })
		return &fakeHandle{fakeNet: n}, nil
	}
	w.games = func() ([]string, error) {
		n.mu.Lock()
		defer n.mu.Unlock()
		return slices.Clone(n.games), nil
	}
	w.online = func(context.Context) bool {
		n.mu.Lock()
		defer n.mu.Unlock()
		return n.noPings
	}
	w.route = func() (ping.Route, error) {
		n.mu.Lock()
		defer n.mu.Unlock()
		r := ping.Route{Router: n.router, Link: cmp.Or(n.link, ping.Cable), Tunnel: n.tunnel, Card: 7, Adapter: "Realtek", DNS: []netip.Addr{homeRouter}}
		if n.tunnel {
			r.Adapter, r.DNS = "Cloudflare WARP Interface Tunnel", []netip.Addr{netip.MustParseAddr("127.0.2.2")}
		}
		return r, n.routerErr
	}
	var in, out float64
	last := time.Now()
	w.moved = func(card uint32) (uint64, uint64, bool) {
		n.mu.Lock()
		defer n.mu.Unlock()
		passed := time.Since(last).Seconds()
		last = last.Add(time.Since(last))
		in, out = in+n.moving.Down*passed*1e6/8, out+n.moving.Up*passed*1e6/8
		return uint64(in), uint64(out), card == 7
	}
	return w
}

// providerWay is the home, two routers of the provider and one of somebody else.
var providerWay = []netip.Addr{homeRouter, netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("10.0.0.2"), netip.MustParseAddr("203.0.113.1")}

// onFakeTime runs test with a watch that's running and turned on, with a game
// picked. Time is fake, so an hour of it takes no time.
func onFakeTime(t *testing.T, test func(t *testing.T, w *Watch, n *fakeNet)) {
	synctest.Test(t, func(t *testing.T) {
		n := &fakeNet{router: homeRouter, dead: map[netip.Addr]bool{}, way: providerWay}
		w := newTestWatch(t, n)
		if err := w.Add("cs2-mumbai"); err != nil {
			t.Fatal(err)
		}
		if err := w.SetOn(true); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); w.Run(ctx) }()
		test(t, w, n)
		cancel()
		<-done
		if n.open != 0 {
			t.Errorf("%d handles left open", n.open)
		}
	})
}

func TestWatchOneEachSecond(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		time.Sleep(time.Minute)
		s := w.Status()
		if !s.On || s.Err != nil || s.Link != ping.Cable || s.Verdict != (Verdict{Fine, Good}) {
			t.Errorf("status = %+v", s)
		}
		for name, b := range map[string]Box{"router": s.Router, "internet": s.Internet, "game": s.Game} {
			if b.State != Good || b.Numbers.Lost != 0 || b.Numbers.Average != 20*time.Millisecond {
				t.Errorf("%s = %+v", name, b)
			}
			if c := n.count(b.Address); c < 59 || c > 60 {
				t.Errorf("%s got %d pings in a minute", name, c)
			}
		}
		if s.Game.Server.Name() != "CS2 Mumbai" || len(s.Servers) != 1 || len(s.Game.Minute) != 60 {
			t.Errorf("game = %+v, %d servers", s.Game, len(s.Servers))
		}
		// Spread out, never two at once.
		n.set(func() {
			for i := 1; i < len(n.sent); i++ {
				if gap := n.sent[i].at.Sub(n.sent[i-1].at); gap < 300*time.Millisecond {
					t.Fatalf("%v and %v only %v apart", n.sent[i-1].addr, n.sent[i].addr, gap)
				}
			}
		})
	})
}

func TestWatchFindsTheProblem(t *testing.T) {
	tests := []struct {
		name string
		dead []netip.Addr
		want Cause
	}{
		{"home", []netip.Addr{homeRouter, first, second, mumbai}, Home},
		{"provider", []netip.Addr{first, second, mumbai}, Provider},
		{"game server", []netip.Addr{mumbai}, GameServer},
		{"slow router", []netip.Addr{homeRouter}, Fine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
				time.Sleep(time.Minute)
				n.set(func() {
					for _, a := range tt.dead {
						n.dead[a] = true
					}
				})
				time.Sleep(15 * time.Second)
				if got := w.Status().Verdict.Cause; got != tt.want {
					t.Errorf("blames %v, want %v", got, tt.want)
				}
				n.set(func() { clear(n.dead) })
				time.Sleep(time.Minute)
				if got := w.Status().Verdict; got != (Verdict{Fine, Good}) {
					t.Errorf("a minute after it's over: %+v", got)
				}
			})
		})
	}
}

// A lost ping takes the whole second. The one after it is a little late, but
// must not be skipped, or a dead place would only be measured half the time.
func TestWatchLostPingsAreAllCounted(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.dead[mumbai] = true })
		time.Sleep(time.Minute)
		if c := n.count(mumbai); c < 58 {
			t.Errorf("%d pings in a minute", c)
		}
		if s := w.Status().Game; s.State != Silent {
			t.Errorf("never answered, but is %v", s.State)
		}
	})
}

func TestWatchSecondInternetHost(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		// The connection is fine all along, and the headline has to say so.
		stillFine := func(when string) {
			for range 60 {
				time.Sleep(time.Second)
				if v := w.Status().Verdict; v != (Verdict{Fine, Good}) {
					t.Fatalf("%s: %+v", when, v)
				}
			}
		}
		time.Sleep(10 * time.Second)
		if n.count(second) != 0 {
			t.Error("asked the second host while the first one answers")
		}
		if err := w.Remove("cs2-mumbai"); err != nil { // So only the internet box counts.
			t.Fatal(err)
		}
		n.set(func() { n.dead[first] = true })
		stillFine("the first stopped")
		if b := w.Status().Internet; b.Address != second || b.State != Good || b.Numbers.Lost != 0 {
			t.Errorf("the first stopped: %+v", b)
		}
		n.set(func() { n.dead[second] = true })
		time.Sleep(time.Minute)
		if s := w.Status(); s.Internet.State != Bad || s.Verdict.Cause != Provider {
			t.Errorf("both stopped: %+v, verdict %+v", s.Internet, s.Verdict)
		}
		n.set(func() { n.dead[first] = false })
		time.Sleep(time.Minute)
		if b := w.Status().Internet; b.Address != first || b.State != Good {
			t.Errorf("the first is back: %+v", b)
		}
	})
}

// A network that blocks 1.1.1.1 isn't a problem of the provider, not even in
// the first seconds.
func TestWatchFirstHostBlocked(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.dead[first] = true })
		for range 60 {
			time.Sleep(time.Second)
			if c := w.Status().Verdict.Cause; c != Unsure && c != Fine {
				t.Fatalf("blames %v", c)
			}
		}
		if s := w.Status(); s.Verdict.Cause != Fine {
			t.Errorf("after a minute: %+v", s)
		}
	})
}

// With no internet at the start, 1.1.1.1 never answered. That must not read
// as "doesn't answer pings".
func TestWatchStartsWithoutInternet(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.dead[first], n.dead[second], n.dead[mumbai] = true, true, true })
		time.Sleep(time.Minute)
		s := w.Status()
		if s.Internet.State != Bad || s.Verdict != (Verdict{Provider, Bad}) {
			t.Errorf("internet %v, verdict %+v", s.Internet.State, s.Verdict)
		}
	})
}

func TestWatchRouterChanges(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.dead[homeRouter] = true })
		time.Sleep(time.Minute)
		n.set(func() { n.router = cafeRouter })
		time.Sleep(20 * time.Second)
		// The pings the old router lost aren't the new one's.
		if b := w.Status().Router; b.Address != cafeRouter || b.State != Good || b.Numbers.Lost != 0 {
			t.Errorf("new network: %+v", b)
		}
		n.set(func() { n.router = netip.Addr{} })
		time.Sleep(20 * time.Second)
		if s := w.Status(); s.Router.State != None || s.Verdict != (Verdict{Fine, Good}) {
			t.Errorf("no router: %+v, verdict %+v", s.Router, s.Verdict)
		}
	})
}

// A tunnel like the Cloudflare 1.1.1.1 app's keeps the router at home, but the
// way to everything else changes. What was measured before says nothing.
func TestWatchTunnelIsAnotherNetwork(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.dead[homeRouter] = true })
		time.Sleep(time.Minute)
		w.mu.Lock()
		w.ways["cs2-mumbai"] = Way{Checked: time.Now()}
		w.mu.Unlock()
		n.set(func() { n.tunnel, n.dead[homeRouter] = true, false })
		time.Sleep(20 * time.Second)
		s := w.Status()
		if !s.Tunnel || s.Router.Address != homeRouter || s.Router.State != Good || s.Router.Numbers.Lost != 0 {
			t.Errorf("tunnel on: tunnel %v, router %+v", s.Tunnel, s.Router)
		}
		if !s.Way.Checked.IsZero() {
			t.Errorf("the way from before the tunnel is still there: %+v", s.Way)
		}
		n.set(func() { n.tunnel = false })
		time.Sleep(20 * time.Second)
		if s := w.Status(); s.Tunnel {
			t.Error("tunnel still on")
		}
	})
}

// The page names the VPN and the DNS, and nothing of the kind without a
// network.
func TestWatchAdapterAndDNS(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		want := func(when, adapter, dns string) {
			t.Helper()
			time.Sleep(20 * time.Second)
			s := w.Status()
			got := ""
			if len(s.DNS) > 0 {
				got = s.DNS[0].String()
			}
			if s.Adapter != adapter || got != dns {
				t.Errorf("%s: %q, DNS %q", when, s.Adapter, got)
			}
		}
		want("at home", "Realtek", homeRouter.String())
		n.set(func() { n.tunnel = true })
		want("with a VPN", "Cloudflare WARP Interface Tunnel", "127.0.2.2")
		n.set(func() { n.routerErr = ping.ErrNoNetwork })
		want("no network", "", "")
	})
}

// Many VPNs block the home network, and Windows refuses those pings at once.
// That's no outage and nobody's fault: the router just can't be measured.
func TestWatchTunnelBlocksHome(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		heard := listen(w)
		time.Sleep(time.Minute)
		n.set(func() { n.tunnel, n.refused = true, map[netip.Addr]bool{homeRouter: true} })
		time.Sleep(time.Minute)
		s := w.Status()
		if s.Router.State != None || s.Verdict != (Verdict{Fine, Good}) {
			t.Errorf("blocked: router %+v, verdict %+v", s.Router, s.Verdict)
		}
		if got := heard(); len(got) != 0 {
			t.Errorf("outages: %+v", got)
		}
		// Like turning on the VPN's local network sharing.
		n.set(func() { n.refused = nil })
		time.Sleep(20 * time.Second)
		if s := w.Status(); s.Router.State != Good {
			t.Errorf("let through again: %+v", s.Router)
		}
	})
}

// Through a tunnel, a network that's really gone still is.
func TestWatchTunnelNoNetwork(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.tunnel = true })
		time.Sleep(time.Minute)
		n.set(func() { n.err = ping.ErrNoNetwork })
		time.Sleep(20 * time.Second)
		if s := w.Status(); s.Verdict.Cause != NoConnection || s.Router.State != Offline {
			t.Errorf("verdict %+v, router %v", s.Verdict, s.Router.State)
		}
		// What the router did before is still there.
		pings, _ := w.Recent(RouterID)
		if s := Sum(pings); s.Measured-s.Lost < 30 {
			t.Errorf("router before the outage: %+v", s)
		}
	})
}

// The WiFi under a tunnel is gone. The tunnel stays, and Windows has no router
// under it. It's the same as no network without a tunnel.
func TestWatchTunnelWiFiGone(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.tunnel = true })
		time.Sleep(time.Minute)
		n.set(func() { n.err, n.routerErr = ping.ErrNoNetwork, ping.ErrNoNetwork })
		time.Sleep(20 * time.Second)
		s := w.Status()
		if s.Verdict.Cause != NoConnection || s.Router.State != Offline || !s.Tunnel {
			t.Errorf("verdict %+v, router %v, tunnel %v", s.Verdict, s.Router.State, s.Tunnel)
		}
		pings, _ := w.Recent(RouterID)
		if s := Sum(pings); s.Measured-s.Lost < 30 {
			t.Errorf("router before the WiFi went: %+v", s)
		}
	})
}

func TestWatchNoNetwork(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		time.Sleep(time.Minute)
		n.set(func() { n.err, n.routerErr = ping.ErrNoNetwork, ping.ErrNoNetwork })
		time.Sleep(20 * time.Second)
		s := w.Status()
		if s.Verdict.Cause != NoConnection || s.Router.State != Offline {
			t.Errorf("verdict %+v, router %v", s.Verdict, s.Router.State)
		}
	})
}

// Seconds without a network belong to no router, so they mustn't stay behind
// in a box that has none.
func TestWatchNoNetworkThenNoRouter(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.err, n.routerErr = ping.ErrNoNetwork, ping.ErrNoNetwork })
		time.Sleep(20 * time.Second)
		if s := w.Status(); s.Router.State != Offline || s.Verdict.Cause != NoConnection {
			t.Errorf("no network: %+v, verdict %+v", s.Router, s.Verdict)
		}
		n.set(func() { n.err, n.routerErr, n.router = nil, nil, netip.Addr{} })
		time.Sleep(time.Minute)
		if s := w.Status(); s.Router.State != None || s.Verdict != (Verdict{Fine, Good}) {
			t.Errorf("no router: %+v, verdict %+v", s.Router, s.Verdict)
		}
	})
}

// From no network to another one, like a phone's hotspot. Every ping since
// then was answered, so nobody is to blame.
func TestWatchJoinsAnotherNetwork(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		// A game server that answers would clear the internet of any blame.
		if err := w.Remove("cs2-mumbai"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		n.set(func() { n.err, n.routerErr = ping.ErrNoNetwork, ping.ErrNoNetwork })
		time.Sleep(20 * time.Second)
		n.set(func() { n.err, n.routerErr, n.router = nil, nil, cafeRouter })
		for range 40 {
			time.Sleep(time.Second)
			if c := w.Status().Verdict.Cause; c != NoConnection && c != Unsure && c != Fine {
				t.Fatalf("blames %v", c)
			}
		}
		if s := w.Status(); s.Verdict != (Verdict{Fine, Good}) {
			t.Errorf("after 40 seconds: %+v", s)
		}
	})
}

// A mistake of ours is no answer either, but it's not the connection's fault.
func TestWatchOurOwnMistake(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		time.Sleep(time.Minute)
		broken := errors.New("wrong argument")
		n.set(func() { n.err = broken })
		time.Sleep(time.Minute)
		s := w.Status()
		if s.Internet.Numbers.Measured != 0 || !errors.Is(s.Internet.Err, broken) || s.Verdict.Cause != Unsure {
			t.Errorf("internet %+v, verdict %+v", s.Internet, s.Verdict)
		}
		n.set(func() { n.err = nil })
		time.Sleep(time.Minute)
		if b := w.Status().Internet; b.State != Good || b.Err != nil {
			t.Errorf("works again: %+v", b)
		}
	})
}

// When the computer sleeps, the time in between isn't a bad connection.
func TestWatchSleep(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		time.Sleep(time.Minute)
		n.set(func() { n.stuck = time.Hour })
		time.Sleep(time.Hour + 20*time.Second)
		before := n.count(homeRouter) + n.count(first) + n.count(mumbai)
		s := w.Status()
		if s.Router.Numbers.Lost+s.Internet.Numbers.Lost+s.Game.Numbers.Lost != 0 || s.Verdict != (Verdict{Fine, Good}) {
			t.Errorf("after sleep: %+v", s)
		}
		// The missed ones aren't made up: 3 a second, no burst.
		time.Sleep(10 * time.Second)
		if c := n.count(homeRouter) + n.count(first) + n.count(mumbai) - before; c > 31 {
			t.Errorf("%d pings in 10 seconds", c)
		}
	})
}

func TestWatchOnOff(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.dead[mumbai] = true })
		// Off while a ping is on its way, on again before it's back.
		time.Sleep(10*time.Second + 800*time.Millisecond)
		for _, on := range []bool{false, true, false} {
			if err := w.SetOn(on); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(2 * time.Second)
		n.set(func() {
			if n.open != 0 {
				t.Errorf("%d handles open while off", n.open)
			}
			n.sent = nil
		})
		time.Sleep(time.Hour)
		if s := w.Status(); len(n.sent) != 0 || s.On || s.Internet.Numbers.Measured != 0 || s.Verdict.Cause != Unsure {
			t.Errorf("off: %d pings, %+v", len(n.sent), s)
		}
		n.set(func() { clear(n.dead) })
		if err := w.SetOn(true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
		if s := w.Status(); s.Verdict != (Verdict{Fine, Good}) {
			t.Errorf("on again: %+v", s)
		}
	})
}

// A ping can't be called back. If it was sent before Stop, its answer must
// not end up in what's measured after the next Start.
func TestWatchLateAnswerAfterStop(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		time.Sleep(10*time.Second + 500*time.Millisecond)
		n.set(func() { n.dead[mumbai] = true })
		time.Sleep(300 * time.Millisecond) // The one at .67 is on its way now.
		n.set(func() { clear(n.dead) })
		if err := errors.Join(w.SetOn(false), w.SetOn(true)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
		if b := w.Status().Game; b.State != Good || b.Numbers.Lost != 0 {
			t.Errorf("game = %+v", b)
		}
	})
}

// Stop can come between the tick and the ping.
func TestWatchStoppedJustBefore(t *testing.T) {
	n := &fakeNet{router: homeRouter}
	w := newTestWatch(t, n)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for i := range w.places {
		w.ping(ctx, i, &fakeHandle{fakeNet: n}, 100)
	}
	if len(n.sent) != 0 || w.places[router].hosts.addr().IsValid() {
		t.Errorf("sent %d pings, router %v", len(n.sent), w.places[router].hosts.addr())
	}
}

func TestEachSecondClockSetBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		start, calls := time.Now(), 0
		clock := func() time.Time {
			if now := time.Now(); now.Sub(start) < 10*time.Second {
				return now
			}
			return time.Now().Add(-time.Hour)
		}
		eachSecond(ctx, clock, 0, func(int64) { calls++ })
		if calls < 18 {
			t.Errorf("%d calls in 20 seconds", calls)
		}
	})
}

func TestWatchServers(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(time.Minute)
		n.set(func() { n.dead[singapore] = true })
		must(w.Add("cs2-singapore"))
		must(w.Add("cs2-singapore")) // Twice is still once.
		time.Sleep(20 * time.Second)
		s := w.Status()
		if len(s.Servers) != 2 || !s.Servers[0].Picked || s.Servers[1].Picked || s.Servers[1].State != Silent {
			t.Fatalf("servers = %+v", s.Servers)
		}
		// The others go on where they were, but for a second or two.
		if b := s.Servers[0]; b.State != Good || b.Numbers.Lost != 0 || b.Numbers.Measured < 27 {
			t.Errorf("Mumbai after adding another one: %+v", b)
		}
		n.set(func() { clear(n.dead) })
		time.Sleep(time.Minute)
		n.set(func() { n.dead[singapore] = true })
		time.Sleep(20 * time.Second)
		if v := w.Status().Verdict; v.Cause != Fine {
			t.Errorf("Mumbai is picked and fine: %+v", v)
		}
		// Right away: the headline mustn't be about the other one.
		must(w.Pick("cs2-singapore"))
		if s := w.Status(); s.Game.Server.ID != "cs2-singapore" || s.Verdict.Cause != GameServer {
			t.Errorf("just picked: %+v, verdict %+v", s.Game.Server, s.Verdict)
		}
		// Its last ping is still out when it goes, and it will be lost. It
		// mustn't land on whoever has its place in the list then.
		time.Sleep(900 * time.Millisecond)
		must(w.Remove("cs2-singapore"))
		if s := w.Status(); len(s.Servers) != 1 || s.Game.Server.ID != "cs2-mumbai" || s.Verdict.Cause != Fine {
			t.Errorf("removed the picked one: %+v", s)
		}
		must(w.Add("cs2-singapore"))
		n.set(func() { clear(n.dead) })
		time.Sleep(10 * time.Second)
		if b := w.Status().Servers[1]; b.State != Good || b.Numbers.Lost != 0 {
			t.Errorf("added again: %+v", b)
		}
		must(w.Remove("cs2-mumbai"))
		must(w.Remove("cs2-singapore"))
		n.set(func() { n.sent = nil })
		time.Sleep(10 * time.Second)
		if s := w.Status(); s.Game.State != None || s.Verdict != (Verdict{Fine, Good}) || n.count(mumbai)+n.count(singapore) > 0 {
			t.Errorf("no servers: %+v", s)
		}
		for id, want := range map[string]error{"nope": ErrUnknown, "no-address": ErrNoAddress} {
			if err := w.Add(id); !errors.Is(err, want) {
				t.Errorf("Add(%s) = %v", id, err)
			}
		}
		if err := w.Pick("cs2-mumbai"); !errors.Is(err, ErrUnknown) {
			t.Errorf("picked one that isn't in the list: %v", err)
		}
	})
}

// Valve gives a place new addresses while it's watched.
func TestWatchServerMoves(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		time.Sleep(10 * time.Minute)
		w.known.(*fakeCatalog).move("cs2-mumbai", mumbai2)
		n.set(func() { n.dead[mumbai] = true })
		time.Sleep(time.Hour)
		if b := w.Status().Game; b.Address != mumbai2 || b.State != Good {
			t.Errorf("moved: %+v", b)
		}
		// Another address more, the one in use stays.
		w.known.(*fakeCatalog).move("cs2-mumbai", mumbai, mumbai2)
		time.Sleep(time.Hour)
		if b := w.Status().Game; b.Address != mumbai2 || b.Numbers.Lost != 0 {
			t.Errorf("one more: %+v", b)
		}
	})
}

func TestTooManyServers(t *testing.T) {
	c := newFakeCatalog()
	for i := range MaxServers + 1 {
		c.list = append(c.list, servers.Server{ID: fmt.Sprint("x-", i), Addresses: []netip.Addr{mumbai}})
	}
	path := filepath.Join(t.TempDir(), "connection.json")
	w := New(path, c)
	for i := range MaxServers {
		if err := w.Add(fmt.Sprint("x-", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Add(fmt.Sprint("x-", MaxServers)); !errors.Is(err, ErrFull) {
		t.Errorf("one too many: %v", err)
	}
	// Someone edited the file.
	if err := os.WriteFile(path, []byte(`{"servers":["x-1","x-1","gone","x-2"],"picked":"gone"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := New(path, c).Status(); len(s.Servers) != 2 || s.Game.Server.ID != "x-1" {
		t.Errorf("odd file: %+v", s)
	}
}

// Without a way to ping, like on Linux for now, the page has to say so.
func TestWatchCantPing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &fakeNet{router: homeRouter}
		w := newTestWatch(t, n)
		works := w.open
		opened := 0
		w.open = func() (pinger, error) {
			if opened++; opened == 2 { // The one before it has to be closed.
				return nil, errors.ErrUnsupported
			}
			return works()
		}
		if err := w.SetOn(true); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); w.Run(ctx) }()
		time.Sleep(time.Minute)
		if s := w.Status(); !s.On || !errors.Is(s.Err, errors.ErrUnsupported) || n.open != 0 {
			t.Errorf("status = %+v, %d handles open", s, n.open)
		}
		if err := w.SetOn(true); err != nil { // Pressing Start again tries again.
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
		if s := w.Status(); s.Err != nil || s.Verdict.Cause != Fine {
			t.Errorf("second try: %+v", s)
		}
		cancel()
		<-done
	})
}

// Start pressed again while the first try is still failing. The second one
// works, so the first one's error must not stay.
func TestWatchStartWhileFailing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &fakeNet{router: homeRouter}
		w := newTestWatch(t, n)
		works, tries := w.open, 0
		w.open = func() (pinger, error) {
			if tries++; tries == 1 {
				time.Sleep(time.Second)
				return nil, errors.New("not now")
			}
			return works()
		}
		if err := w.SetOn(true); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); w.Run(ctx) }()
		time.Sleep(500 * time.Millisecond)
		if err := w.SetOn(true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
		if s := w.Status(); s.Err != nil || s.Verdict.Cause != Fine {
			t.Errorf("status = %+v", s)
		}
		cancel()
		<-done
	})
}

func TestSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connection.json")
	known := newFakeCatalog()
	if s := New(path, known).Status(); s.On || len(s.Servers) != 0 {
		t.Error("on, or with a server, before anyone asked for it")
	}
	w := New(path, known)
	if err := errors.Join(w.Add("cs2-mumbai"), w.Add("cs2-singapore"), w.Pick("cs2-singapore"), w.SetOn(true)); err != nil {
		t.Fatal(err)
	}
	if s := New(path, known).Status(); !s.On || len(s.Servers) != 2 || s.Game.Server.ID != "cs2-singapore" || s.Game.Address != singapore {
		t.Errorf("after a restart: %+v", s)
	}
	// Nobody agreed to anything in a file that can't be read.
	if err := os.WriteFile(path, []byte(`{"on":true,"game":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := New(path, known).Status(); s.On {
		t.Error("a broken file turned it on")
	}
	// A save that fails changes nothing.
	w = New(filepath.Join(t.TempDir(), "gone", "connection.json"), known)
	if err := w.SetOn(true); err == nil || w.Status().On {
		t.Errorf("err = %v, on = %v", err, w.Status().On)
	}
}

// Two games can use the same server, and a test can ask one that's watched.
func TestNoOverlap(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.far = map[netip.Addr]time.Duration{mumbai: 300 * time.Millisecond} })
		c := w.known.(*fakeCatalog)
		c.mu.Lock()
		c.list = append(c.list, servers.Server{ID: "cod-mumbai", Game: "CoD", City: "Mumbai", Addresses: []netip.Addr{mumbai}})
		c.mu.Unlock()
		if err := w.Add("cod-mumbai"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		s, _ := c.Find("cs2-mumbai")
		trials, err := w.Try(t.Context(), []servers.Server{s})
		if err != nil {
			t.Fatal(err)
		}
		if trials[0].Numbers.Lost > 0 {
			t.Errorf("the test lost %d", trials[0].Numbers.Lost)
		}
		for _, b := range w.Status().Servers {
			if b.Numbers.Lost > 0 {
				t.Errorf("%s lost %d", b.Server.Name(), b.Numbers.Lost)
			}
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.overlaps > 0 {
			t.Errorf("%d pings to an address that was being asked already", n.overlaps)
		}
	})
}

// The bars go up to the right edge, also while the newest ping is out.
func TestMinuteIsFull(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, _ *fakeNet) {
		time.Sleep(2 * time.Minute)
		for range 20 {
			time.Sleep(50 * time.Millisecond)
			m := w.Status().Game.Minute
			if _, ok := m[0].RTT(); !ok {
				t.Error("the oldest is missing")
			}
			if _, ok := m[len(m)-1].RTT(); !ok {
				t.Error("the newest is missing")
			}
		}
	})
}

// Turning Net Fusion on or off takes the network away for a moment. Nobody is to
// blame for that, but a real outage right after still counts.
func TestWatchNetFusionSwitches(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		take := listen(w)
		gone := func(yes bool) {
			n.set(func() { n.dead[homeRouter], n.dead[first], n.dead[second] = yes, yes, yes })
		}
		time.Sleep(time.Minute)
		w.Switching()
		gone(true)
		time.Sleep(6 * time.Second)
		gone(false)
		time.Sleep(3 * time.Second)
		if s := w.Status(); s.Router.Numbers.Lost != 0 || s.Internet.Numbers.Lost != 0 || s.Verdict != (Verdict{Fine, Good}) {
			t.Errorf("after the switch: %+v, router %+v, internet %+v", s.Verdict, s.Router.Numbers, s.Internet.Numbers)
		}
		if got := take(); len(got) != 0 {
			t.Errorf("logged %+v", got)
		}
		w.Switching()
		gone(true)
		time.Sleep(time.Minute)
		if got := take(); len(got) == 0 {
			t.Error("the internet stayed away, and no outage")
		}
		// One that goes on stays one, also with two switches in a row.
		w.Switching()
		time.Sleep(6 * time.Second)
		w.Switching()
		time.Sleep(time.Minute)
		for _, o := range take() {
			if o.State != Going {
				t.Errorf("cut in two: %+v", o)
			}
		}
	})
}

// Off the route, the game server only comes back while its game runs.
func TestSetOnRoute(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(time.Minute)
		n.set(func() { n.dead[mumbai] = true })
		time.Sleep(20 * time.Second)
		if s := w.Status(); s.OffRoute || s.Verdict.Cause == Fine {
			t.Fatalf("before: off %v, %+v", s.OffRoute, s.Verdict)
		}
		must(w.SetOnRoute(false))
		// Right away, and the server in the list goes on.
		if s := w.Status(); !s.OffRoute || s.Verdict.Cause != Fine || len(s.Servers) != 1 || s.Servers[0].Numbers.Measured == 0 {
			t.Errorf("off: %v, %+v, %+v", s.OffRoute, s.Verdict, s.Servers)
		}
		if !New(w.path, w.known).saved.OffRoute {
			t.Error("not saved")
		}
		n.set(func() { clear(n.dead) })
		n.play("CS2")
		time.Sleep(20 * time.Second)
		if s := w.Status(); s.OffRoute || s.Game.Server.ID != "cs2-mumbai" {
			t.Errorf("while playing: off %v, %s", s.OffRoute, s.Game.Server.ID)
		}
		n.play()
		time.Sleep(30 * time.Second)
		if !w.Status().OffRoute {
			t.Error("still there after the game")
		}
		// Picking one in the list means it, also the same one.
		must(w.Pick("cs2-mumbai"))
		if w.Status().OffRoute {
			t.Error("picked, but not on the route")
		}
		must(w.SetOnRoute(false))
		must(w.Add("cs2-singapore")) // Only one more in the list.
		if !w.Status().OffRoute {
			t.Error("adding another one brought it back")
		}
		must(w.SetOnRoute(true))
		if w.Status().OffRoute {
			t.Error("not back")
		}
		must(w.SetOnRoute(false))
		must(w.Remove("cs2-mumbai"))
		must(w.Remove("cs2-singapore"))
		must(w.Add("cs2-singapore")) // The first one is picked right away.
		if w.Status().OffRoute {
			t.Error("the first server isn't on the route")
		}
	})
}

func TestSetGoogle(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		cloudflare, google := internetHosts[0], internetHosts[1]
		n.set(func() { n.far = map[netip.Addr]time.Duration{cloudflare: 120 * time.Millisecond} })
		time.Sleep(time.Minute)
		if b := w.Status().Internet; b.Address != cloudflare || b.Numbers.Average != 120*time.Millisecond {
			t.Fatalf("before: %+v", b)
		}
		if err := w.SetGoogle(true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		s := w.Status()
		if b := s.Internet; b.Address != google || b.State != Good || b.Numbers.Average != 20*time.Millisecond || b.Numbers.Lost != 0 {
			t.Errorf("Cloudflare's numbers are mixed in: %+v", b)
		}
		if s.Router.State != Good || s.Game.State != Good {
			t.Errorf("the others started over: %+v, %+v", s.Router, s.Game)
		}
		if again := New(w.path, w.known).Status(); !again.On {
			t.Errorf("the other settings are gone: %+v", again)
		}
		again := New(w.path, w.known)
		if got := again.places[internet].hosts.addr(); got != google {
			t.Errorf("after a restart it's %v", got)
		}
		n.set(func() { n.dead[google] = true })
		time.Sleep(time.Minute)
		if b := w.Status().Internet; b.Address != cloudflare {
			t.Errorf("Google is gone, and it isn't on Cloudflare: %+v", b)
		}
		// An outage that takes both says nothing about Cloudflare or Google.
		for _, long := range []time.Duration{5, 9, 30} {
			n.set(func() { n.dead[google], n.dead[cloudflare] = false, false })
			if err := w.SetGoogle(true); err != nil {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Second)
			n.set(func() { n.dead[google], n.dead[cloudflare] = true, true })
			time.Sleep(long * time.Second)
			n.set(func() { n.dead[google], n.dead[cloudflare] = false, false })
			time.Sleep(5 * time.Second)
			if b := w.Status().Internet; b.Address != google {
				t.Errorf("%d seconds without internet, and it's on %v", long, b.Address)
			}
		}
		n.set(func() { n.dead[google] = true })
		time.Sleep(time.Minute)
		// It went over by itself, so this has to go back though it's saved already.
		n.set(func() { n.dead[google] = false })
		if err := w.SetGoogle(true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		if b := w.Status().Internet; b.Address != google {
			t.Errorf("didn't go back to Google: %+v", b)
		}
		if err := w.SetGoogle(false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		if b := w.Status().Internet; b.Address != cloudflare || b.Numbers.Average != 120*time.Millisecond {
			t.Errorf("back on Cloudflare: %+v", b)
		}
	})
}
