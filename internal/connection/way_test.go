package connection

import (
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/servers"
)

func TestDetour(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ping, near int // Real ones from India, December 2026.
		want       bool
	}{
		{"Dubai", 138, 64, true}, {"Sydney", 258, 150, true}, {"Seoul", 159, 123, true},
		{"Mumbai", 43, 41, false}, {"Tokyo", 135, 123, false},
		{"far away, 10% is normal", 269, 244, false}, {"São Paulo", 379, 341, false}, {"Stockholm", 199, 180, false},
		{"faster than the other", 64, 138, false},
		{"nothing to compare", 138, 0, false}, {"no answer", 0, 64, false},
	} {
		w := Way{Ping: time.Duration(tc.ping) * time.Millisecond, NearPing: time.Duration(tc.near) * time.Millisecond}
		if got := w.Detour(); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

// twoInMumbai adds a second server in the city, from another game.
func twoInMumbai(w *Watch, n *fakeNet) {
	c := w.known.(*fakeCatalog)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = append(c.list,
		servers.Server{ID: "same-address", Game: "Deadlock", City: "Mumbai", Addresses: []netip.Addr{mumbai}},
		servers.Server{ID: "valorant-mumbai", Game: "Valorant", City: "Mumbai", Addresses: []netip.Addr{mumbai2}})
}

var (
	secondRouter = netip.MustParseAddr("10.47.0.1")
	fifthRouter  = netip.MustParseAddr("203.0.113.44")
)

func TestCheckWay(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		twoInMumbai(w, n)
		if got := w.Status().Way; !got.Checked.IsZero() {
			t.Errorf("before: %+v", got)
		}
		n.set(func() {
			n.way = []netip.Addr{homeRouter, secondRouter, {}, {}, fifthRouter, {}, {}, {}, {}, {}}
			n.far = map[netip.Addr]time.Duration{mumbai: 90 * time.Millisecond, mumbai2: 40 * time.Millisecond}
		})
		time.Sleep(20 * time.Second)
		start := time.Now()
		if err := w.CheckWay(t.Context(), "cs2-mumbai", true); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 14*time.Second {
			t.Errorf("took %v", took)
		}
		got := w.Status().Way
		if !got.Detour() || got.Ping != 90*time.Millisecond || got.NearPing != 40*time.Millisecond || got.Near.ID != "valorant-mumbai" || got.NearAddress != mumbai2 || !got.Arrived {
			t.Errorf("way = %+v", got)
		}
		var addrs []netip.Addr
		for _, r := range got.Routers {
			addrs = append(addrs, r.Address)
		}
		if !slices.Equal(addrs, n.way) {
			t.Errorf("routers = %v", addrs)
		}
		time.Sleep(2 * time.Second)
		// The normal pings mustn't notice any of this.
		if lost := w.Status().Game.Numbers.Lost; lost != 0 {
			t.Errorf("%d normal pings got lost", lost)
		}
		if err := w.CheckWay(t.Context(), "cs2-singapore", true); !errors.Is(err, ErrNotWatched) {
			t.Errorf("one that isn't in the list: %v", err)
		}
		// Another network has other ways.
		n.set(func() { n.router = cafeRouter })
		time.Sleep(15 * time.Second)
		if got := w.Status().Way; !got.Checked.IsZero() {
			t.Errorf("on another network: %+v", got)
		}
	})
}

// The server is back in the middle of the check. A result without a ping can't
// say that it arrived.
func TestCheckWayBackAgain(t *testing.T) {
	for _, after := range []time.Duration{3 * time.Second, 6500 * time.Millisecond} {
		onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
			n.set(func() { n.way, n.dead[mumbai] = slices.Repeat([]netip.Addr{secondRouter}, 10), true })
			time.Sleep(2 * time.Second)
			go func() {
				time.Sleep(after)
				n.set(func() { clear(n.dead) })
			}()
			if err := w.CheckWay(t.Context(), "cs2-mumbai", true); err != nil {
				t.Fatal(err)
			}
			got := w.Status().Way
			if got.Arrived != (got.Ping > 0) || len(got.Routers) != 10 {
				t.Errorf("back after %v: ping %v, arrived %v, %d routers", after, got.Ping, got.Arrived, len(got.Routers))
			}
			if after == 3*time.Second && got.Ping == 0 {
				t.Error("gave up on the server itself after two pings")
			}
		})
	}
}

// Everything that can be slow at once: it still has to end with a result.
func TestCheckWaySlowest(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		twoInMumbai(w, n)
		n.set(func() { n.way, n.dead[mumbai2] = make([]netip.Addr, maxRouters-1), true })
		time.Sleep(2 * time.Second)
		start := time.Now()
		if err := w.CheckWay(t.Context(), "cs2-mumbai", true); err != nil {
			t.Errorf("after %v: %v", time.Since(start), err)
		}
	})
}

func TestCheckWaySilent(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.way, n.dead[mumbai] = []netip.Addr{homeRouter, {}, fifthRouter, {}}, true })
		time.Sleep(2 * time.Second)
		if err := w.CheckWay(t.Context(), "cs2-mumbai", true); err != nil {
			t.Fatal(err)
		}
		got := w.Status().Way
		if got.Ping != 0 || got.Arrived || got.Detour() || got.Near.ID != "" || len(got.Routers) != 3 || got.Routers[2].Address != fifthRouter {
			t.Errorf("way = %+v", got)
		}
	})
}

func TestWayWhilePlaying(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		twoInMumbai(w, n)
		h := hearSessions(w)
		// Once at the start, and once more after a spike, but not at once.
		checks := func() int { return n.count(mumbai2) / wayPings }
		n.play("CS2")
		time.Sleep(5 * time.Minute)
		if c := checks(); c != 1 {
			t.Errorf("%d checks after the start", c)
		}
		n.set(func() {
			n.far = map[netip.Addr]time.Duration{mumbai: 100 * time.Millisecond}
		})
		time.Sleep(3 * time.Minute)
		if c := checks(); c != 1 {
			t.Errorf("%d checks right after a spike", c)
		}
		time.Sleep(4 * time.Minute)
		if c := checks(); c != 2 {
			t.Errorf("%d checks after 10 minutes", c)
		}
		time.Sleep(15 * time.Minute)
		if c := checks(); c != 2 {
			t.Errorf("%d checks without another spike", c)
		}
		n.play()
		time.Sleep(20 * time.Second)
		got := h.ended()
		if len(got) != 1 || got[0].Lost != 0 {
			t.Fatalf("sessions = %+v", got)
		}
		// With the route, so the page can show later where it went.
		d := got[0].Detour
		if d.Ping != 100*time.Millisecond || d.NearPing != 20*time.Millisecond || d.Address != mumbai || d.NearAddress != mumbai2 || d.At.IsZero() || d.Tunnel || len(d.Routers) == 0 {
			t.Errorf("detour = %+v", d)
		}
	})
}

// A test that runs at that moment, or a change in the list, mustn't use up the
// check at the start of a game.
func TestWayInterrupted(t *testing.T) {
	for name, interrupt := range map[string]func(t *testing.T, w *Watch, n *fakeNet){
		"busy": func(t *testing.T, w *Watch, _ *fakeNet) {
			w.trying <- struct{}{}
			time.Sleep(20 * time.Second)
			<-w.trying
		},
		"another server added": func(t *testing.T, w *Watch, _ *fakeNet) {
			time.Sleep(7 * time.Second)
			if err := w.Add("cs2-singapore"); err != nil {
				t.Fatal(err)
			}
		},
		"another network": func(t *testing.T, w *Watch, n *fakeNet) {
			time.Sleep(40 * time.Second)
			n.set(func() { n.router = cafeRouter })
			time.Sleep(12 * time.Second)
		},
	} {
		t.Run(name, func(t *testing.T) {
			onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
				twoInMumbai(w, n)
				time.Sleep(2 * time.Second)
				n.play("CS2")
				interrupt(t, w, n)
				time.Sleep(40 * time.Second)
				if w.Status().Way.Checked.IsZero() {
					t.Error("not checked")
				}
			})
		})
	}
}

// One lost answer while it looks for the distance.
func TestWayLostAnswer(t *testing.T) {
	for lose := range 5 {
		onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
			n.set(func() { n.way = slices.Repeat([]netip.Addr{secondRouter}, 10); n.loseTrace = lose + 1 })
			time.Sleep(2 * time.Second)
			if err := w.CheckWay(t.Context(), "cs2-mumbai", true); err != nil {
				t.Fatal(err)
			}
			if got := w.Status().Way; len(got.Routers) != 10 || !got.Arrived {
				t.Errorf("answer %d lost: %d routers, arrived %v", lose, len(got.Routers), got.Arrived)
			}
		})
	}
}

func TestQuietPart(t *testing.T) {
	ms := func(list ...int) (out []time.Duration) {
		for _, n := range list {
			out = append(out, time.Duration(n)*time.Millisecond)
		}
		return out
	}
	for _, tc := range []struct {
		pings []time.Duration
		want  int
	}{
		{ms(0), 500}, {ms(700), 1200}, {ms(333, 833), 583}, {ms(200, 400), 800}, {ms(800, 100, 300), 550},
	} {
		if got := quietPart(tc.pings); got%time.Second != ms(tc.want)[0]%time.Second {
			t.Errorf("%v: %v, want %d ms", tc.pings, got, tc.want)
		}
	}
}

// Turning a tunnel on during a check keeps the router, but the way the check
// found isn't the one on this network.
func TestCheckWayTunnelTurnedOn(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		twoInMumbai(w, n)
		n.set(func() {
			n.way = []netip.Addr{homeRouter, secondRouter, {}, {}, fifthRouter, {}, {}, {}, {}, {}}
			n.far = map[netip.Addr]time.Duration{mumbai: 90 * time.Millisecond, mumbai2: 40 * time.Millisecond}
		})
		time.Sleep(20 * time.Second)
		go func() {
			time.Sleep(time.Second)
			n.set(func() { n.tunnel = true })
		}()
		if err := w.CheckWay(t.Context(), "cs2-mumbai", true); !errors.Is(err, ErrNotWatched) {
			t.Errorf("err = %v", err)
		}
		if got := w.Status().Way; !got.Checked.IsZero() {
			t.Errorf("kept the way from before the tunnel: %+v", got)
		}
	})
}

// Only the button sends more than one probe. The checks that start by themselves
// run while someone plays.
func TestCheckWayProbes(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() {
			n.way = []netip.Addr{homeRouter, secondRouter, {}, fifthRouter, {}}
			n.routerTook = []time.Duration{9 * time.Millisecond, 3 * time.Millisecond, 5 * time.Millisecond}
		})
		time.Sleep(2 * time.Second)
		if err := w.CheckWay(t.Context(), "cs2-mumbai", false); err != nil {
			t.Fatal(err)
		}
		small := n.routerSaid
		if err := w.CheckWay(t.Context(), "cs2-mumbai", true); err != nil {
			t.Fatal(err)
		}
		if more := n.routerSaid - small - small; more != moreProbes {
			t.Errorf("%d probes more than the small check", more)
		}
		if got := w.Status().Way.Routers; got[3] != (Router{Address: fifthRouter, Ping: 3 * time.Millisecond}) {
			t.Errorf("with the button: %+v", got[3])
		}
	})
}

// The map shows the loss of 10 minutes, 30 seconds say too little.
func TestStatusLoss(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		time.Sleep(20 * time.Second)
		n.set(func() { n.dead[mumbai] = true })
		time.Sleep(20 * time.Second)
		n.set(func() { clear(n.dead) })
		time.Sleep(5 * time.Minute)
		got := w.Status()
		if got.Game.Numbers.Lost != 0 || got.Long.Lost < 15 || got.Long.Lost > 25 || got.Long.Measured < 300 {
			t.Errorf("30 seconds: %+v, 10 minutes: %+v", got.Game.Numbers, got.Long)
		}
	})
}
