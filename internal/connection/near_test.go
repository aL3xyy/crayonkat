package connection

import (
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
)

func TestNearFindsTheProvider(t *testing.T) {
	const silent, target = "", "1.1.1.1"
	for _, tt := range []struct {
		name string
		way  []string // After the router at home.
		want uint8
	}{
		{"private routers inside the provider, the last one counts", []string{"10.0.0.1", "172.16.0.1", "192.168.9.1", "203.0.113.1", target}, 4},
		{"one of them silent", []string{"10.0.0.1", silent, "100.64.0.1", silent, "203.0.113.1", target}, 4},
		{"a public one right behind the home", []string{"203.0.113.1", "198.51.100.1", target}, 2},
		// The second one could be another router at home.
		{"private, then public", []string{"192.168.1.1", "203.0.113.1", "198.51.100.1", target}, 3},
		{"far behind silent ones it could be anybody's", []string{silent, silent, "203.0.113.1", target}, 0},
		{"none answers", []string{silent, silent, silent, silent, silent, silent, silent, silent, silent, silent, silent, silent}, 0},
		{"only the home, then the target", []string{"192.168.1.1", target}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var n near
			answer := func(ttl uint8) (ping.Reply, error) {
				if i := int(ttl) - nearFirst; i < len(tt.way) && tt.way[i] != silent {
					return ping.Reply{From: netip.MustParseAddr(tt.way[i]), RTT: 12 * time.Millisecond}, nil
				}
				return ping.Reply{}, ping.ErrNoAnswer
			}
			sent := 0
			for second := range int64(100) {
				if ttl := n.ask(second); ttl != 0 {
					sent++
					r, err := answer(ttl)
					n.heard(second, r, err)
				}
			}
			if n.at != tt.want {
				t.Errorf("found router %d, want %d", n.at, tt.want)
			}
			if got := n.Ping(); (got > 0) != (tt.want > 0) || got != 0 && got != 12*time.Millisecond {
				t.Errorf("ping %v", got)
			}
			if sent > 45 {
				t.Errorf("%d packets in 100 seconds", sent)
			}
		})
	}
}

func TestNearKeepsUp(t *testing.T) {
	var n near
	inside, outside := netip.MustParseAddr("10.0.0.3"), netip.MustParseAddr("203.0.113.1")
	n.at, n.private = 3, true
	var asked []int64
	for second := range int64(20) {
		if n.ask(second) == 3 {
			asked = append(asked, second)
			n.heard(second, ping.Reply{From: inside, RTT: time.Duration(second+1) * time.Millisecond}, nil)
		}
	}
	if !slices.Equal(asked, []int64{0, 1, 2, 5, 10, 15}) {
		t.Errorf("asked in the seconds %v", asked)
	}
	// 1, 2, 3, 6, 11 and 16 ms. One slow answer doesn't change much.
	if got := n.Ping(); got != 6*time.Millisecond {
		t.Errorf("ping %v", got)
	}
	// Another way: at the same distance there's one of somebody else now.
	n.heard(20, ping.Reply{From: outside, RTT: 80 * time.Millisecond}, nil)
	if n.at != 0 || n.Ping() != 0 {
		t.Errorf("still at %d with %v", n.at, n.Ping())
	}
	n = near{at: 3, private: true, pings: []time.Duration{1, 2, 3}}
	for i := range int64(nearLost) {
		n.heard(i, ping.Reply{}, ping.ErrNoAnswer)
	}
	if n.at != 0 || n.Ping() != 0 {
		t.Error("it's gone, but still has a number")
	}
}

func TestWatchPingsTheProvider(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		time.Sleep(20 * time.Second)
		if got := w.Status().Provider; got != time.Millisecond {
			t.Errorf("ping to the provider = %v", got)
		}
		// Through a tunnel, the way starts somewhere else.
		n.set(func() { n.tunnel = true })
		time.Sleep(15 * time.Second)
		if got := w.Status().Provider; got != 0 {
			t.Errorf("in a tunnel: %v", got)
		}
		n.set(func() { n.tunnel = false })
		time.Sleep(30 * time.Second)
		if got := w.Status().Provider; got != time.Millisecond {
			t.Errorf("after it: %v", got)
		}
		if err := w.SetOn(false); err != nil {
			t.Fatal(err)
		}
		if got := w.Status().Provider; got != 0 {
			t.Errorf("turned off: %v", got)
		}
	})
}

// After an outage, the number has to be back soon: that's when it's needed.
func TestNearAfterAnOutage(t *testing.T) {
	var n near
	for second := range int64(300) {
		if ttl := n.ask(second); ttl != 0 {
			r, err := ping.Reply{From: netip.MustParseAddr("10.0.0.3"), RTT: time.Millisecond}, error(nil)
			if second < 60 || ttl > 4 {
				r, err = ping.Reply{}, ping.ErrNoAnswer
			}
			n.heard(second, r, err)
		}
		if second == 180 && n.Ping() == 0 {
			t.Error("two minutes after the outage there's still no number")
		}
	}
}

// Two pings to the same address at once lose an answer.
func TestProviderPingsKeepOutOfTheWay(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() {
			n.way = []netip.Addr{homeRouter, {}} // The search gets as far as the target.
			n.far = map[netip.Addr]time.Duration{first: 300 * time.Millisecond}
			n.overlaps = 0
		})
		time.Sleep(time.Hour)
		n.set(func() {
			if n.overlaps != 0 {
				t.Errorf("%d pings got in the way of each other", n.overlaps)
			}
		})
	})
}
