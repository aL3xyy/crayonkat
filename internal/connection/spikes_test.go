package connection

import (
	"net/netip"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
)

func TestSpikeCause(t *testing.T) {
	const ok, slow = 200, 1000 // 20 and 100 ms.
	for _, tc := range []struct {
		name                   string
		link                   ping.Link
		game, router, internet []Ping // After 10 quiet seconds, before 3 more.
		want                   SpikeCauses
	}{
		{"all slow on WiFi", ping.WiFi, []Ping{slow, slow, slow}, []Ping{slow, slow, slow}, []Ping{slow, slow, slow}, SpikeCauses{WiFi: 1}},
		{"all slow on a cable", ping.Cable, []Ping{slow, slow}, []Ping{slow, slow}, []Ping{slow, slow}, SpikeCauses{Home: 1}},
		{"router fine", ping.WiFi, []Ping{slow, slow, slow}, []Ping{ok, ok, ok}, []Ping{slow, slow, slow}, SpikeCauses{Provider: 1}},
		{"only the server", ping.WiFi, []Ping{slow, slow}, []Ping{ok, ok}, []Ping{ok, ok}, SpikeCauses{GameServer: 1}},
		{"a router that's slow to answer", ping.WiFi, []Ping{slow, slow}, []Ping{slow, slow}, []Ping{ok, ok}, SpikeCauses{GameServer: 1}},
		{"lost is slow too", ping.WiFi, []Ping{slow, slow}, []Ping{Lost, Lost}, []Ping{Lost, slow}, SpikeCauses{WiFi: 1}},
		{"the server lost some in between", ping.WiFi, []Ping{slow, Lost, slow}, []Ping{slow, slow, slow}, []Ping{slow, slow, slow}, SpikeCauses{WiFi: 1}},
		// The pings of a second aren't sent at the same moment.
		{"one ping, seen by all", ping.WiFi, []Ping{ok, slow, ok}, []Ping{slow, ok, ok}, []Ping{ok, ok, slow}, SpikeCauses{WiFi: 1}},
		{"one ping, seen by nobody else", ping.WiFi, []Ping{slow}, []Ping{ok}, []Ping{ok}, SpikeCauses{TooShort: 1}},
		{"one ping, the router missed it", ping.WiFi, []Ping{slow}, []Ping{ok}, []Ping{slow}, SpikeCauses{TooShort: 1}},
		{"one blip in a long one", ping.WiFi, []Ping{slow, slow, slow, slow, slow}, []Ping{ok, ok, ok, ok, ok}, []Ping{ok, slow, ok, ok, ok}, SpikeCauses{GameServer: 1}},
		{"one blip while the server loses pings", ping.WiFi, []Ping{slow, Lost, Lost, Lost, Lost, Lost}, []Ping{ok, ok, ok, ok, ok, ok}, []Ping{ok, ok, ok, slow, ok, ok}, SpikeCauses{GameServer: 1}},
		{"others not measured", ping.WiFi, []Ping{slow, slow}, []Ping{NotMeasured, NotMeasured}, []Ping{NotMeasured, NotMeasured}, SpikeCauses{TooShort: 1}},
		{"two", ping.WiFi, []Ping{slow, slow, ok, slow, slow}, []Ping{slow, slow, ok, ok, ok}, []Ping{slow, slow, ok, ok, ok}, SpikeCauses{WiFi: 1, GameServer: 1}},
		{"no spike", ping.WiFi, []Ping{ok, ok}, []Ping{slow, slow}, []Ping{slow, slow}, SpikeCauses{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r running
			for range 10 {
				r.add(ok, ok, ok, tc.link)
			}
			for i := range tc.game {
				r.add(tc.game[i], tc.router[i], tc.internet[i], tc.link)
			}
			for range 3 {
				r.add(ok, ok, ok, tc.link)
			}
			if r.causes != tc.want {
				t.Errorf("causes = %+v, want %+v", r.causes, tc.want)
			}
		})
	}
}

func TestSpikeSilentRouter(t *testing.T) {
	var r running
	for range 10 {
		r.add(200, Lost, 200, ping.WiFi)
	}
	r.add(1000, Lost, 1000, ping.WiFi)
	r.add(1000, Lost, 1000, ping.WiFi)
	r.endSpike() // The game was closed in the middle of it.
	r.endSpike()
	if want := (SpikeCauses{HomeOrProvider: 1}); r.causes != want {
		t.Errorf("causes = %+v, want %+v", r.causes, want)
	}
}

// From the pings to the session, with a cable plugged in halfway.
func TestSessionCauses(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		h := hearSessions(w)
		slow := func(places ...netip.Addr) {
			n.set(func() {
				n.far = map[netip.Addr]time.Duration{}
				for _, p := range places {
					n.far[p] = 150 * time.Millisecond
				}
			})
			time.Sleep(4 * time.Second)
			n.set(func() { n.far = nil })
			time.Sleep(30 * time.Second)
		}
		n.set(func() { n.link = ping.WiFi })
		n.play("CS2")
		time.Sleep(2 * time.Minute)
		slow(homeRouter, first, mumbai)
		n.set(func() { n.link = ping.Cable })
		time.Sleep(20 * time.Second)
		slow(homeRouter, first, mumbai)
		slow(first, mumbai)
		slow(mumbai)
		n.play()
		time.Sleep(20 * time.Second)
		got := h.ended()
		if len(got) != 1 {
			t.Fatalf("sessions = %+v", got)
		}
		if want := (SpikeCauses{WiFi: 1, Home: 1, Provider: 1, GameServer: 1}); got[0].Causes != want || got[0].Spikes != 4 {
			t.Errorf("%d spikes, %+v, want %+v", got[0].Spikes, got[0].Causes, want)
		}
	})
}

// A spike right before another network or a cable was found is still about the
// WiFi it happened on.
func TestSpikeThenNewNetwork(t *testing.T) {
	for i := range 20 {
		wait, to := i%10, []netip.Addr{homeRouter, cafeRouter}[i/10] // The network is looked up every 10 seconds.
		onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
			h := hearSessions(w)
			n.set(func() { n.link = ping.WiFi })
			n.play("CS2")
			time.Sleep(2*time.Minute + time.Duration(wait)*time.Second)
			slow := 150 * time.Millisecond
			n.set(func() { n.far = map[netip.Addr]time.Duration{homeRouter: slow, first: slow, mumbai: slow} })
			time.Sleep(3 * time.Second)
			n.set(func() { n.far, n.router, n.link = nil, to, ping.Cable })
			time.Sleep(time.Minute)
			n.play()
			time.Sleep(20 * time.Second)
			if got := h.ended(); len(got) != 1 || got[0].Causes != (SpikeCauses{WiFi: 1}) {
				t.Errorf("to %v, after %d more seconds: %+v", to, wait, got)
			}
		})
	}
}

// What was usual on the old network says nothing about the new one.
func TestSpikesOnNewNetwork(t *testing.T) {
	for _, tc := range []struct {
		name   string
		router netip.Addr // The new one.
		want   SpikeCauses
	}{
		{"a router that ignores pings", cafeRouter, SpikeCauses{HomeOrProvider: 1}},
		{"no router, like with a VPN", netip.Addr{}, SpikeCauses{HomeOrProvider: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
				h := hearSessions(w)
				n.set(func() { n.link = ping.WiFi })
				n.play("CS2")
				time.Sleep(2*time.Minute + 950*time.Millisecond) // After the pings of this second.
				w.mu.Lock()
				w.looked = time.Time{} // Notice it at once.
				w.mu.Unlock()
				// Everything is 80 ms further away there. That's no spike.
				far := 100 * time.Millisecond
				n.set(func() {
					n.router, n.dead[cafeRouter] = tc.router, true
					n.far = map[netip.Addr]time.Duration{first: far, mumbai: far}
				})
				time.Sleep(time.Minute)
				n.set(func() { n.far = map[netip.Addr]time.Duration{first: 2 * far, mumbai: 2 * far} })
				time.Sleep(4 * time.Second)
				n.set(func() { n.far = map[netip.Addr]time.Duration{first: far, mumbai: far} })
				time.Sleep(time.Minute)
				n.play()
				time.Sleep(20 * time.Second)
				if got := h.ended(); len(got) != 1 || got[0].Causes != tc.want || got[0].Spikes != 1 {
					t.Errorf("sessions = %+v, want %+v", got, tc.want)
				}
			})
		})
	}
}

// The other host's usual ping says nothing about this one's.
func TestSpikeAfterSetGoogle(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		h := hearSessions(w)
		n.set(func() { n.far = map[netip.Addr]time.Duration{first: 120 * time.Millisecond} })
		if err := w.SetGoogle(true); err != nil {
			t.Fatal(err)
		}
		n.play("CS2")
		time.Sleep(2*time.Minute + 950*time.Millisecond)
		if err := w.SetGoogle(false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(25 * time.Second)
		n.set(func() { n.far[mumbai] = 200 * time.Millisecond })
		time.Sleep(4 * time.Second)
		n.set(func() { delete(n.far, mumbai) })
		time.Sleep(time.Minute)
		n.play()
		time.Sleep(20 * time.Second)
		if got := h.ended(); len(got) != 1 || got[0].Causes != (SpikeCauses{GameServer: 1}) || got[0].Spikes != 1 {
			t.Errorf("sessions = %+v", got)
		}
	})
}
