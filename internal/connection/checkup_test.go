package connection

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestGrade(t *testing.T) {
	for _, tt := range []struct {
		down, up int
		want     string
	}{{20, 49, "A"}, {50, 20, "B"}, {20, 80, "C"}, {220, 80, "D"}, {30, 420, "F"}, {15, 15, "A"}} {
		b := Busy{Idle: 20 * time.Millisecond, Down: Loaded{Ping: time.Duration(tt.down) * time.Millisecond}, Up: Loaded{Ping: time.Duration(tt.up) * time.Millisecond}}
		if got := b.Grade(); got != tt.want {
			t.Errorf("20 to %d and %d ms: %s, want %s", tt.down, tt.up, got, tt.want)
		}
	}
}

// slowLine is a line where the pings to the internet take longer while it's full.
func slowLine(w *Watch, n *fakeNet, down, up time.Duration) {
	w.fill = func(ctx context.Context, isUp bool, _ int64, moved *atomic.Int64) error {
		n.set(func() {
			n.far = map[netip.Addr]time.Duration{first: map[bool]time.Duration{false: down, true: up}[isUp]}
		})
		defer n.set(func() { n.far = nil })
		for ctx.Err() == nil {
			time.Sleep(10 * time.Millisecond)
			moved.Add(125_000) // 100 Mbps
		}
		return nil
	}
	w.lookUp = func(_ context.Context, server string) (time.Duration, error) {
		if server == "" {
			return 90 * time.Millisecond, nil
		}
		return 0, errors.New("blocked")
	}
}

func TestCheckup(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		slowLine(w, n, 50*time.Millisecond, 300*time.Millisecond)
		total := heardMinutes(w)
		time.Sleep(40 * time.Second)
		var steps []Step
		start := time.Now()
		c, err := w.Checkup(t.Context(), true, func(s Step) { steps = append(steps, s) })
		if err != nil || c.BusyErr != nil {
			t.Fatal(err, c.BusyErr)
		}
		if took := time.Since(start); took > 30*time.Second {
			t.Errorf("took %v", took)
		}
		if want := []Step{StepPing, StepDNS, StepIdle, StepDown, StepUp}; !slices.Equal(steps, want) {
			t.Errorf("steps %v", steps)
		}
		if c.Router.State != Good || c.Internet.State != Good || c.DNS != 90*time.Millisecond || c.OtherDNS != 0 {
			t.Errorf("%+v", c)
		}
		b := c.Busy
		if b.Idle != 20*time.Millisecond || b.Down.Ping != 50*time.Millisecond || b.Up.Ping != 300*time.Millisecond || b.Grade() != "D" {
			t.Errorf("%+v, grade %s", b, b.Grade())
		}
		if mbps := b.Down.Speed / 1e6; mbps < 95 || mbps > 105 {
			t.Errorf("%.0f Mbps, want 100", mbps)
		}
		// The test must not leave a spike or lost pings, and it goes on after.
		pings, _ := w.Recent(InternetID)
		if s := Sum(pings); s.Highest > 20*time.Millisecond || s.Lost > 0 {
			t.Errorf("in the chart: %+v", s)
		}
		time.Sleep(20 * time.Second)
		if s := w.Status(); s.Internet.State != Good || s.Verdict.Cause != Fine {
			t.Errorf("after it: %v, %v", s.Internet.State, s.Verdict)
		}
		time.Sleep(time.Minute)
		if measured, _ := total(InternetID); measured < 40 {
			t.Errorf("only %d seconds saved", measured)
		}
		if n.overlaps > 0 {
			t.Errorf("%d times two pings at once to the same address", n.overlaps)
		}
	})
}

func TestCheckupWithout(t *testing.T) {
	refused := errors.New("429")
	tests := []struct {
		name  string
		busy  bool
		spoil func(w *Watch, n *fakeNet)
		check func(c Checkup) bool
	}{
		{"not asked for", false, func(*Watch, *fakeNet) {}, func(c Checkup) bool { return errors.Is(c.BusyErr, ErrNotAsked) }},
		{"refused", true, func(w *Watch, _ *fakeNet) {
			w.fill = func(context.Context, bool, int64, *atomic.Int64) error { return refused }
		}, func(c Checkup) bool { return errors.Is(c.BusyErr, ErrNoLoad) && errors.Is(c.BusyErr, refused) }},
		{"nothing moves", true, func(w *Watch, _ *fakeNet) {
			w.fill = func(ctx context.Context, _ bool, _ int64, _ *atomic.Int64) error { <-ctx.Done(); return nil }
		}, func(c Checkup) bool { return errors.Is(c.BusyErr, ErrNoLoad) }},
		{"one host down", true, func(_ *Watch, n *fakeNet) { n.dead[first] = true }, func(c Checkup) bool {
			return c.BusyErr == nil && c.Internet.State == Good && c.Internet.Address == second
		}},
		{"no internet", true, func(_ *Watch, n *fakeNet) { n.dead[first], n.dead[second] = true, true }, func(c Checkup) bool {
			return errors.Is(c.BusyErr, ErrNoneAnswered) && c.Internet.State == Silent && c.Router.State == Good
		}},
		{"line drops right away", true, func(w *Watch, n *fakeNet) {
			time.AfterFunc(time.Second, func() { n.set(func() { n.dead[first], n.dead[second] = true, true }) })
			w.lookUp = func(context.Context, string) (time.Duration, error) {
				time.Sleep(3 * lookUpWithin)
				return 0, errors.New("silent")
			}
		}, func(c Checkup) bool {
			return errors.Is(c.BusyErr, ErrShaky) && c.Internet.State == Bad && c.Router.State == Good
		}},
		{"line drops after the first part", true, func(w *Watch, n *fakeNet) {
			w.lookUp = func(context.Context, string) (time.Duration, error) {
				n.set(func() { n.dead[first], n.dead[second] = true, true })
				return 0, errors.New("silent")
			}
		}, func(c Checkup) bool { return errors.Is(c.BusyErr, ErrShaky) && c.Internet.State == Good }},
		{"no router", false, func(_ *Watch, n *fakeNet) { n.router = netip.Addr{} }, func(c Checkup) bool { return c.Router.State == None }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := &fakeNet{router: homeRouter, dead: map[netip.Addr]bool{}}
				w := newTestWatch(t, n)
				slowLine(w, n, 50*time.Millisecond, 50*time.Millisecond)
				tt.spoil(w, n)
				start := time.Now()
				c, err := w.Checkup(t.Context(), tt.busy, func(Step) {})
				if took := time.Since(start); took > 40*time.Second {
					t.Errorf("took %v", took) // The page stops waiting after 70 s.
				}
				if err != nil || !tt.check(c) {
					t.Errorf("%+v, %v", c, err)
				}
				if w.paused || n.open != 0 {
					t.Errorf("paused %v, %d handles open", w.paused, n.open)
				}
			})
		})
	}
}

// Closing the window has to stop the traffic right away.
func TestCheckupStops(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		slowLine(w, n, 50*time.Millisecond, 50*time.Millisecond)
		ctx, cancel := context.WithCancel(t.Context())
		var at time.Time
		_, err := w.Checkup(ctx, true, func(s Step) {
			if s == StepDown {
				at = time.Now().Add(3 * time.Second)
				time.AfterFunc(3*time.Second, cancel)
			}
		})
		if late := time.Since(at); !errors.Is(err, context.Canceled) || late > 200*time.Millisecond {
			t.Errorf("%v, %v too late", err, late)
		}
		if len(w.trying) != 0 {
			t.Error("still busy")
		}
	})
}

// The data limit ends it early, and there has to be a grade anyway.
func TestCheckupFastLine(t *testing.T) {
	for _, tt := range []struct {
		name   string
		inOne  int64 // Bytes in 10 ms.
		gbps   float64
		wanted error
	}{
		{"2 Gbps", 2_500_000, 2, nil},
		{"5 Gbps", 6_250_000, 5, nil},
		{"40 Gbps", 50_000_000, 0, ErrTooFast},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := &fakeNet{router: homeRouter, dead: map[netip.Addr]bool{}}
				w := newTestWatch(t, n)
				slowLine(w, n, 0, 0)
				w.fill = func(ctx context.Context, _ bool, most int64, moved *atomic.Int64) error {
					n.set(func() { n.far = map[netip.Addr]time.Duration{first: 50 * time.Millisecond} })
					defer n.set(func() { n.far = nil })
					for ctx.Err() == nil && moved.Load() < most {
						time.Sleep(10 * time.Millisecond)
						moved.Add(tt.inOne)
					}
					return nil
				}
				c, err := w.Checkup(t.Context(), true, func(Step) {})
				if err != nil || !errors.Is(c.BusyErr, tt.wanted) {
					t.Fatal(err, c.BusyErr)
				}
				if tt.wanted != nil {
					return
				}
				if gbps := c.Busy.Down.Speed / 1e9; c.Busy.Grade() != "B" || gbps < tt.gbps*.9 || gbps > tt.gbps*1.1 {
					t.Errorf("grade %s at %.1f Gbps", c.Busy.Grade(), gbps)
				}
			})
		})
	}
}

// dnsServer answers every question with an address, but not the first ones.
func dnsServer(t *testing.T, silent int) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			if silent > 0 {
				silent--
				continue
			}
			end := 12 // The question starts after the header: labels, a 0, type and class.
			for end < n && buf[end] != 0 {
				end += int(buf[end]) + 1
			}
			end += 5
			answer := append([]byte{buf[0], buf[1], 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0}, buf[12:end]...)
			answer = append(answer, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 203, 0, 113, 7)
			_, _ = conn.WriteTo(answer, from)
		}
	}()
	return conn.LocalAddr().String()
}

// One lost packet doesn't mean the server is down.
func TestLookUpTime(t *testing.T) {
	if took, err := LookUpTime(t.Context(), dnsServer(t, 1)); err != nil || took <= 0 || took > 500*time.Millisecond {
		t.Errorf("one lost packet: %v, %v", took, err)
	}
	start := time.Now()
	if took, err := LookUpTime(t.Context(), dnsServer(t, 1000)); err == nil {
		t.Errorf("a silent server: %v", took)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("gave up after %v", took)
	}
}

// A DNS server on the same computer can answer within one step of the clock.
// The checkup takes 0 for no answer, so that has to be more than 0.
func TestLookUpTimeFast(t *testing.T) {
	server := dnsServer(t, 0)
	for range 300 {
		if took, err := LookUpTime(t.Context(), server); err != nil || took <= 0 {
			t.Fatalf("took %v, %v", took, err)
		}
	}
}

// A VPN that blocks the home network: the router can't be measured, and
// that's no network problem.
func TestCheckupTunnelBlocksHome(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		w.lookUp = func(context.Context, string) (time.Duration, error) { return 20 * time.Millisecond, nil }
		n.set(func() { n.tunnel, n.refused = true, map[netip.Addr]bool{homeRouter: true} })
		time.Sleep(20 * time.Second)
		c, err := w.Checkup(t.Context(), false, func(Step) {})
		if err != nil {
			t.Fatal(err)
		}
		if c.Router.State != None || c.Internet.State != Good {
			t.Errorf("router %+v, internet %+v", c.Router, c.Internet)
		}
	})
}
