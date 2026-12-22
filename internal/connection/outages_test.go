package connection

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Each letter is one second. For the internet: a answers, x lost, t lost while a
// normal connection works, n no network, . not measured. For the router the same, or "" if it always answers.
func TestOutages(t *testing.T) {
	x := func(n int) string { return strings.Repeat("x", n) }
	n := func(n int) string { return strings.Repeat("n", n) }
	type want struct {
		start, end int64
		state      OutageState
		cause      Cause
	}
	tests := []struct {
		name             string
		internet, router string
		silentRouter     bool
		want             []want // The last word on each outage.
	}{
		{name: "fine", internet: "aaaaaaaaaa"},
		{name: "4 lost isn't one", internet: "aa" + x(4) + "aaa"},
		{name: "one host gone", internet: "aaxxxaxaaaa"},
		{name: "5 lost", internet: "aa" + x(5) + "aaa", want: []want{{2, 7, Over, Provider}}},
		{name: "still going", internet: "aa" + x(8), want: []want{{2, 9, Going, Provider}}},
		{name: "one answer isn't the end", internet: "aa" + x(6) + "a" + x(5) + "aaa", want: []want{{2, 14, Over, Provider}}},
		{name: "two outages", internet: "aa" + x(5) + "aaaa" + x(5) + "aaa", want: []want{{2, 7, Over, Provider}, {11, 16, Over, Provider}}},
		{name: "router silent too", internet: "aa" + x(6) + "aaa", router: "aa" + x(6) + "aaa", want: []want{{2, 8, Over, Home}}},
		{name: "router that never answers", internet: "aa" + x(6) + "aaa", router: x(11), silentRouter: true, want: []want{{2, 8, Over, HomeOrProvider}}},
		{name: "cable out", internet: "aa" + n(6) + "aaa", router: "aa" + n(6) + "aaa", want: []want{{2, 8, Over, NoConnection}}},
		{name: "router restarts, its line takes longer", internet: "aa" + x(12) + "aaa", router: "aa" + x(4) + "aaaaaaaaaaa", want: []want{{2, 14, Over, Provider}}},
		{name: "asleep in the middle", internet: "aa" + x(8) + strings.Repeat(".", 20) + "aaa", want: []want{{2, 9, Unseen, Provider}}},
		{name: "asleep after the first answer", internet: "aa" + x(8) + "a" + strings.Repeat(".", 20) + "aaa", want: []want{{2, 10, Over, Provider}}},
		{name: "3 lost with a gap", internet: "aaxx....xaaa"},
		{name: "back just before the check", internet: "aa" + x(4) + "taaa", want: []want{{2, 7, Over, Provider}}},
		{name: "back during the check", internet: "aa" + x(4) + "t.xaaa", want: []want{{2, 9, Over, Provider}}},
		{name: "pings blocked, then not", internet: "aa" + x(4) + "t" + x(5) + x(4) + "t" + x(3) + "aaa"},
		{name: "pings blocked, then really gone", internet: "aa" + x(4) + "t" + x(5) + x(6) + "aaa", want: []want{{12, 18, Over, Provider}}},
		// The first ping after sleep is often lost.
		{name: "asleep in one, then a lost ping", internet: "aa" + x(8) + strings.Repeat(".", 80) + "taaa", want: []want{{2, 9, Unseen, Provider}}},
		{name: "4 lost, asleep, then a lost ping", internet: "aa" + x(4) + strings.Repeat(".", 80) + "taaa"},
		{name: "a few seconds missing", internet: "aa" + x(4) + "..." + x(4) + "aaa", want: []want{{2, 13, Over, Provider}}},
		// WiFi needs a moment after a start and after sleep.
		{name: "start without WiFi", internet: n(20) + "aaa"},
		{name: "wakes up without WiFi", internet: "aaa" + strings.Repeat(".", 20) + n(20) + "aaa"},
		{name: "starts in an outage", internet: x(40) + "aaa", want: []want{{0, 40, Over, Provider}}},
	}
	const begin = 1_800_000_000
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pings := map[byte]Ping{'a': took(20 * time.Millisecond), 'x': Lost, 't': Lost, 'n': NoNetwork, '.': NotMeasured}
			var o outages
			var got []want
			for i := range tt.internet {
				router := pings['a']
				if tt.router != "" {
					router = pings[tt.router[i]]
				}
				second := begin + int64(i)
				list := []Outage(nil)
				if tt.internet[i] == 't' && o.due(second) {
					list = o.works(second)
				} else {
					list = o.next(second, pings[tt.internet[i]], router, !tt.silentRouter)
				}
				for _, out := range list {
					w := want{out.Start.Unix() - begin, out.End.Unix() - begin, out.State, out.Cause}
					if n := len(got); n > 0 && got[n-1].start == w.start {
						got[n-1] = w
					} else {
						got = append(got, w)
					}
				}
			}
			// One that's still going is only handed over once a minute.
			if n := len(got); n > 0 && got[n-1].state == Going {
				got[n-1].end = o.last - begin
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// A power cut can come any time, so a long one is saved while it goes on.
func TestOutagesSavedWhileGoing(t *testing.T) {
	var o outages
	o.next(1000, took(time.Millisecond), Lost, false)
	saves := 0
	for s := int64(1001); s <= 1000+10*60; s++ {
		saves += len(o.next(s, Lost, Lost, false))
	}
	if saves < 10 || saves > 11 {
		t.Errorf("%d saves in 10 minutes", saves)
	}
}

func TestOutagesClockSetBack(t *testing.T) {
	var o outages
	o.next(1000, took(time.Millisecond), Lost, false)
	for s := int64(1001); s < 1010; s++ {
		o.next(s, Lost, Lost, false)
	}
	got := o.next(500, Lost, Lost, false)
	if len(got) != 1 || got[0].State != Unseen || got[0].End.Before(got[0].Start) {
		t.Errorf("got %+v", got)
	}
}

// listen returns a function that gives the outages since the last call.
func listen(w *Watch) (take func() []Outage) {
	var heard []Outage // Under w.mu, which the watch holds when it reports.
	w.OnOutage(func(o Outage) { heard = append(heard, o) })
	return func() []Outage {
		synctest.Wait()
		w.mu.Lock()
		defer w.mu.Unlock()
		list := heard
		heard = nil
		return list
	}
}

// An office or a VPN can block pings while everything else works.
func TestWatchPingsBlocked(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		take := listen(w)
		time.Sleep(time.Minute)
		n.set(func() { n.dead[first], n.dead[second], n.noPings = true, true, true })
		time.Sleep(10 * time.Minute)
		if got := take(); len(got) != 0 {
			t.Fatalf("logged %+v", got)
		}
		// Now it's really gone, and then only the pings are.
		n.set(func() { n.noPings = false })
		time.Sleep(30 * time.Second)
		n.set(func() { n.noPings = true })
		time.Sleep(10 * time.Minute)
		if got := take(); len(got) != 2 || got[1].State != Over || got[1].End.Sub(got[1].Start) > 2*time.Minute {
			t.Errorf("got %+v", got)
		}
	})
}

// With many servers the router's ping can still be on its way.
func TestRouterPing(t *testing.T) {
	w := newTestWatch(t, &fakeNet{})
	w.places[router].track.put(100, Lost)
	for second, want := range map[int64]Ping{100: Lost, 101: Lost, 102: NotMeasured} {
		if got := w.routerPing(second); got != want {
			t.Errorf("second %d: %v, want %v", second, got, want)
		}
	}
}

func TestWatchOutages(t *testing.T) {
	dead := func(n *fakeNet, yes bool, addrs ...netip.Addr) {
		n.set(func() {
			for _, a := range addrs {
				n.dead[a] = yes
			}
		})
	}
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		take := listen(w)
		time.Sleep(time.Minute)
		dead(n, true, first) // Only Cloudflare. Not an outage.
		time.Sleep(time.Minute)
		if got := take(); len(got) != 0 {
			t.Fatalf("one host down: %+v", got)
		}
		dead(n, true, second)
		time.Sleep(20 * time.Second)
		dead(n, false, first, second)
		time.Sleep(20 * time.Second)
		got := take()
		if len(got) != 2 || got[0].State != Going || got[1].State != Over || got[1].Cause != Provider {
			t.Fatalf("got %+v", got)
		}
		if took := got[1].End.Sub(got[1].Start); took < 18*time.Second || took > 23*time.Second {
			t.Errorf("took %v, want about 20 s", took)
		}
		// Stop in the middle of one: nobody sees the end.
		dead(n, true, first, second, homeRouter)
		time.Sleep(10 * time.Second)
		if err := w.SetOn(false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		if got = take(); len(got) != 2 || got[1].State != Unseen || got[1].Cause != Home {
			t.Errorf("stopped: %+v", got)
		}
	})
}
