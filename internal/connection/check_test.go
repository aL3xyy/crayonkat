package connection

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

func TestCheck(t *testing.T) {
	broken := errors.New("wrong argument")
	tests := []struct {
		name, id string
		set      func(n *fakeNet)
		status   probe.Status
		reason   probe.Reason
	}{
		{"answers", "cs2-mumbai", nil, probe.StatusUp, ""},
		{"one lost", "cs2-mumbai", func(n *fakeNet) { n.loseFirst = map[netip.Addr]bool{mumbai: true} }, probe.StatusUp, ""},
		{"silent", "cs2-mumbai", func(n *fakeNet) { n.dead[mumbai] = true }, probe.StatusDown, probe.ReasonTimeout},
		{"only the second address", "two", func(n *fakeNet) { n.dead[mumbai] = true }, probe.StatusUp, ""},
		// Some networks let no pings out. Then every server is silent.
		{"pings blocked", "cs2-mumbai", func(n *fakeNet) {
			n.dead[mumbai], n.dead[internetHosts[0]], n.dead[internetHosts[1]] = true, true, true
		}, probe.StatusUnknown, probe.ReasonNoPing},
		{"one internet host answers", "cs2-mumbai", func(n *fakeNet) { n.dead[mumbai], n.dead[internetHosts[0]] = true, true }, probe.StatusDown, probe.ReasonTimeout},
		// Someone else's server says nothing about the game.
		{"silent stand-in", "stand-in", func(n *fakeNet) { n.dead[singapore] = true }, probe.StatusUnknown, probe.ReasonNoPing},
		{"no network", "cs2-mumbai", func(n *fakeNet) { n.err = ping.ErrNoNetwork }, probe.StatusUnknown, probe.ReasonNoInternet},
		{"our mistake", "cs2-mumbai", func(n *fakeNet) { n.err = broken }, probe.StatusUnknown, probe.ReasonOther},
		{"not in the list", "gone", nil, probe.StatusUnknown, probe.ReasonOther},
		{"no address", "no-address", nil, probe.StatusUnknown, probe.ReasonOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := &fakeNet{dead: map[netip.Addr]bool{}}
				w := newTestWatch(t, n)
				c := w.known.(*fakeCatalog)
				c.list = append(c.list, servers.Server{ID: "stand-in", StandIn: true, Addresses: []netip.Addr{singapore}},
					servers.Server{ID: "two", Addresses: []netip.Addr{mumbai, mumbai2}})
				if tt.set != nil {
					tt.set(n)
				}
				start := time.Now()
				target := probe.GameScheme + tt.id
				res := w.Check(t.Context(), target)
				if res.Status != tt.status || res.Reason != tt.reason || res.Target != target {
					t.Errorf("got %+v, want %s %s", res, tt.status, tt.reason)
				}
				if res.Status == probe.StatusUp && res.Latency != 20*time.Millisecond {
					t.Errorf("latency %v, want the ping", res.Latency)
				}
				if took := time.Since(start); took > 7*time.Second {
					t.Errorf("took %v", took)
				}
				if n.open != 0 {
					t.Errorf("%d handles left open", n.open)
				}
			})
		})
	}
}

// Closing CrayonKat during the last ping mustn't leave a DOWN in the history.
func TestCheckStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newTestWatch(t, &fakeNet{dead: map[netip.Addr]bool{mumbai: true}})
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc((checkPings-1)*answerWithin+answerWithin/2, cancel)
		if res := w.Check(ctx, "game://cs2-mumbai"); res.Status != probe.StatusUnknown || res.Reason != probe.ReasonCanceled {
			t.Errorf("got %+v", res)
		}
	})
}

// A lookup is 40 requests, too many to do with every check.
func TestCheckRefreshesOnceAnHour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newTestWatch(t, &fakeNet{})
		c := w.known.(*fakeCatalog)
		for range 120 {
			w.Check(t.Context(), "game://cs2-mumbai")
			time.Sleep(time.Minute)
		}
		if c.refreshed < 2 || c.refreshed > 3 {
			t.Errorf("refreshed %d times in 2 hours", c.refreshed)
		}
		// Added while the internet was gone, it mustn't wait an hour.
		c.refreshed = 0
		for range 60 {
			w.Check(t.Context(), "game://no-address")
			time.Sleep(time.Minute)
		}
		if c.refreshed < 11 || c.refreshed > 13 {
			t.Errorf("without an address: refreshed %d times in an hour", c.refreshed)
		}
		c.refreshed = 0
		w = newTestWatch(t, &fakeNet{})
		w.known = c
		w.open = func() (pinger, error) { return nil, errors.New("only on Windows") }
		if w.Check(t.Context(), "game://cs2-mumbai"); c.refreshed != 0 {
			t.Error("looked up addresses it can't ping")
		}
	})
}
