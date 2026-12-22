package connection

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

func TestRate(t *testing.T) {
	steady := func(ms, lost int) []Ping {
		p := slices.Repeat([]Ping{Ping(ms * 10)}, tryPings-lost)
		return append(slices.Repeat([]Ping{Lost}, lost), p...)
	}
	shaky := func(low, high int) []Ping { return slices.Repeat([]Ping{Ping(low * 10), Ping(high * 10)}, tryPings/2) }
	tests := []struct {
		name  string
		pings []Ping
		want  Play
	}{
		{"near", steady(69, 0), Smooth},
		{"one lost", steady(30, 1), Smooth},
		{"further away", steady(70, 0), Playable},
		{"two lost", steady(30, 2), Playable},
		{"jumps a bit", shaky(20, 40), Playable},
		{"far", steady(120, 0), Laggy},
		{"shown as 70 ms", slices.Repeat([]Ping{696}, tryPings), Playable},
		{"four lost", steady(30, 4), Laggy},
		{"jumps a lot", shaky(10, 90), Laggy},
		{"all lost", steady(30, tryPings), Laggy},
		{"network gone", append(steady(30, 0)[1:], NoNetwork), Laggy},
	}
	for _, tt := range tests {
		if got := rate(tt.pings); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

// games makes n servers, each a bit further away than the one before.
func games(n int, net *fakeNet) (list []servers.Server) {
	net.far = map[netip.Addr]time.Duration{}
	for i := range n {
		addr := netip.AddrFrom4([4]byte{155, 133, 1, byte(i + 1)})
		net.far[addr] = time.Duration(10+20*i) * time.Millisecond
		list = append(list, servers.Server{ID: fmt.Sprint(i), Addresses: []netip.Addr{addr}})
	}
	return list
}

func TestTry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &fakeNet{dead: map[netip.Addr]bool{}}
		w := newTestWatch(t, n)
		list := games(12, n)
		// The nearest only answers at its second address, and the next not at all.
		n.dead[mumbai] = true
		list[0].Addresses = append([]netip.Addr{mumbai}, list[0].Addresses...)
		n.dead[list[1].Addresses[0]] = true
		slices.Reverse(list)

		start := time.Now()
		got, err := w.Try(t.Context(), list)
		if err != nil {
			t.Fatal(err)
		}
		var order []string
		for _, tr := range got {
			order = append(order, tr.Server.ID+" "+tr.Play.String())
			if tr.Numbers.Measured != tryPings || tr.Numbers.Lost != 0 {
				t.Errorf("%s: %+v", tr.Server.ID, tr.Numbers)
			}
		}
		if want := []string{"0 Smooth", "2 Smooth", "3 Playable", "4 Playable", "5 Playable", "6 Laggy", "7 Laggy", "8 Laggy"}; !slices.Equal(order, want) {
			t.Errorf("%v, want %v", order, want)
		}
		if took := time.Since(start); took > 13*time.Second {
			t.Errorf("took %v", took)
		}
		// Never two at the same moment in the long round, that's a burst.
		at := map[time.Time]int{}
		for _, s := range n.sent {
			if s.at.Sub(start) > 4*time.Second {
				at[s.at]++
			}
		}
		for when, times := range at {
			if times > 1 {
				t.Errorf("%d pings at once after %v", times, when.Sub(start))
			}
		}
		if n.open != 0 {
			t.Errorf("%d handles left open", n.open)
		}
	})
}

func TestTryFails(t *testing.T) {
	ours := errors.New("wrong argument")
	tests := []struct {
		name   string
		after  time.Duration // The first round is over long before 3 seconds.
		spoil  func(w *Watch, n *fakeNet, cancel func())
		want   error
		within time.Duration
	}{
		{"window closed", 3 * time.Second, func(_ *Watch, _ *fakeNet, cancel func()) { cancel() }, context.Canceled, 4 * time.Second},
		{"our mistake", 3 * time.Second, func(_ *Watch, n *fakeNet, _ func()) { n.set(func() { n.err = ours }) }, ours, 4 * time.Second},
		{"none answers", 0, func(_ *Watch, n *fakeNet, _ func()) { n.set(func() { n.err = ping.ErrNoAnswer }) }, ErrNoneAnswered, 6 * time.Second},
		{"can't open", time.Millisecond, func(w *Watch, _ *fakeNet, _ func()) {}, errors.ErrUnsupported, 2 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := &fakeNet{dead: map[netip.Addr]bool{}}
				w := newTestWatch(t, n)
				list := games(4, n)
				if tt.want == errors.ErrUnsupported {
					opened, open := 0, w.open
					w.open = func() (pinger, error) { // Fine in the first round, not in the second.
						if opened++; opened > len(list)+2 {
							return nil, errors.ErrUnsupported
						}
						return open()
					}
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tt.after == 0 {
					tt.spoil(w, n, cancel)
				} else {
					time.AfterFunc(tt.after, func() { tt.spoil(w, n, cancel) })
				}
				start := time.Now()
				if got, err := w.Try(ctx, list); !errors.Is(err, tt.want) || got != nil {
					t.Errorf("%v, err %v", got, err)
				}
				if took := time.Since(start); took > tt.within {
					t.Errorf("took %v", took)
				}
				if n.open != 0 {
					t.Errorf("%d handles left open", n.open)
				}
				// And the next one doesn't have to wait for it.
				if len(w.once) != 0 {
					t.Error("still holds the slot")
				}
			})
		})
	}
}

// The people who test their connection are the ones who lose packets.
func TestTryLostFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &fakeNet{dead: map[netip.Addr]bool{}}
		w := newTestWatch(t, n)
		list := games(3, n)
		n.loseFirst = map[netip.Addr]bool{list[0].Addresses[0]: true}
		got, err := w.Try(t.Context(), list)
		if err != nil || len(got) != 3 || got[0].Server.ID != "0" {
			t.Errorf("the nearest is missing: %v, %v", got, err)
		}
	})
}

// Every lost ping takes a second, so 20 of them would take too long.
func TestTryLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &fakeNet{dead: map[netip.Addr]bool{}}
		w := newTestWatch(t, n)
		list := games(4, n)
		time.AfterFunc(2*time.Second, func() {
			n.set(func() {
				for _, s := range list {
					n.dead[s.Addresses[0]] = true
				}
			})
		})
		start := time.Now()
		got, err := w.Try(t.Context(), list)
		if err != nil || len(got) != 4 || got[0].Play != Laggy {
			t.Errorf("%v, %v", got, err)
		}
		if took := time.Since(start); took > 14*time.Second {
			t.Errorf("silent halfway: took %v", took)
		}

		list = games(60, n)
		for _, s := range list {
			n.dead[s.Addresses[0]] = true
		}
		start = time.Now()
		if _, err := w.Try(t.Context(), list); !errors.Is(err, ErrNoneAnswered) {
			t.Errorf("err = %v", err)
		}
		if took := time.Since(start); took > 6*time.Second {
			t.Errorf("silent from the start: took %v", took)
		}
	})
}

func TestTryTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &fakeNet{dead: map[netip.Addr]bool{}}
		w := newTestWatch(t, n)
		list := games(4, n)
		ctx, cancel := context.WithCancel(t.Context())
		first := make(chan error)
		go func() { _, err := w.Try(ctx, list); first <- err }()
		time.Sleep(2 * time.Second)
		// The picker doesn't have to wait for the long round.
		start := time.Now()
		if got, err := w.Once(t.Context(), list); err != nil || len(got) != 4 || time.Since(start) > time.Second {
			t.Errorf("picker: %v, %v after %v", got, err, time.Since(start))
		}
		if _, err := w.Try(t.Context(), list); !errors.Is(err, ErrBusy) {
			t.Errorf("second test: err = %v", err)
		}
		// Closed and started again: the old one needs a moment to end.
		cancel()
		go func() { <-first }()
		if _, err := w.Try(t.Context(), list); err != nil {
			t.Errorf("after closing the first: %v", err)
		}
	})
}

// The picker can take 7 seconds on a bad line. That time mustn't be missing
// in the test, or it would leave out servers it never asked.
func TestTryWhilePicking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &fakeNet{dead: map[netip.Addr]bool{}}
		w := newTestWatch(t, n)
		// The only one that answers gets its turn after 4 of the 5 seconds.
		list := games(33, n)
		for _, s := range list[:32] {
			n.dead[s.Addresses[0]] = true
		}
		done, err := w.oneSweep(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Try(t.Context(), list); !errors.Is(err, ErrBusy) {
			t.Errorf("err = %v", err)
		}
		time.AfterFunc(1500*time.Millisecond, done)
		if got, err := w.Try(t.Context(), list); err != nil || len(got) != 1 {
			t.Errorf("after the picker: %v, %v", got, err)
		}
		if len(w.once) != 0 || len(w.trying) != 0 {
			t.Error("still holds a slot")
		}
	})
}
