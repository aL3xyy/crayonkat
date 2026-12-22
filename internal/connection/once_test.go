package connection

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/servers"
)

func TestOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &fakeNet{dead: map[netip.Addr]bool{mumbai: true, singapore: true}}
		w := newTestWatch(t, n)
		list := []servers.Server{
			{ID: "second address", Addresses: []netip.Addr{mumbai, mumbai2}},
			{ID: "dead", Addresses: []netip.Addr{singapore}},
			{ID: "none"},
		}
		n.sent = nil
		for i := range 40 {
			list = append(list, servers.Server{ID: fmt.Sprint(i), Addresses: []netip.Addr{first}})
		}
		got, err := w.Once(t.Context(), list)
		if err != nil || len(got) != 41 || got["second address"] != 20*time.Millisecond {
			t.Errorf("%d answers, %v, err %v", len(got), got, err)
		}
		if len(n.sent) != 4 { // Mumbai twice, Singapore, and one for the 40 that share an address.
			t.Errorf("%d pings", len(n.sent))
		}
		// Out of time: what's there by then counts, and nothing is left open.
		n.set(func() { n.dead[first] = true })
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		if got, err := w.Once(ctx, list); err != nil || len(got) != 1 { // Mumbai needs 1.02 seconds.
			t.Errorf("out of time: %v, %v", got, err)
		}
		w.open = func() (pinger, error) { return nil, errors.ErrUnsupported }
		if _, err := w.Once(t.Context(), list); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("err = %v", err)
		}
		if n.open != 0 {
			t.Errorf("%d handles left open", n.open)
		}
	})
}
