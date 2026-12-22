package fusion

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/traffic"
)

// fake is a Windows where everything happens at once, unless a test holds it.
type fake struct {
	mu      sync.Mutex
	links   []Link
	vpn     bool
	game    string
	err     error         // What starting the helper answers.
	hold    chan struct{} // Windows asks until this closes.
	closing chan struct{} // The helper puts things back until this closes.
	helpers []*fakeHelper
	around  bool
	refuse  error            // What the test server says to a test of all of them.
	speed   map[string]int64 // Bytes per second, "" is together.
}

type fakeHelper struct {
	f      *fake
	report func(report)
	gone   func()
	orders []order
	closed bool
}

func (h *fakeHelper) Send(o order) error {
	h.f.mu.Lock()
	h.orders = append(h.orders, o)
	h.f.mu.Unlock()
	if o.On {
		h.report(report{On: true, Links: h.f.links})
	}
	return nil
}

func (h *fakeHelper) Close() {
	if h.f.closing != nil {
		<-h.f.closing
	}
	h.f.mu.Lock()
	h.closed = true
	h.f.mu.Unlock()
	h.gone()
}

func (f *fake) system() *system {
	return &system{
		links: func() ([]Link, error) { return f.links, nil },
		vpn:   func() bool { return f.vpn },
		start: func(_ context.Context, rep func(report), gone func()) (helper, error) {
			f.mu.Lock()
			hold, err := f.hold, f.err
			f.mu.Unlock()
			if hold != nil {
				<-hold
			}
			if err != nil {
				return nil, err
			}
			h := &fakeHelper{f: f, report: rep, gone: gone}
			f.mu.Lock()
			f.helpers = append(f.helpers, h)
			f.mu.Unlock()
			return h, nil
		},
		games: func() ([]string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.game == "" {
				return nil, nil
			}
			return []string{f.game}, nil
		},
		around: func(yes bool) { f.mu.Lock(); f.around = yes; f.mu.Unlock() },
		fill: func(ctx context.Context, p part, moved func(int64)) error {
			if p.link == together && f.refuse != nil {
				return f.refuse
			}
			start, tick := time.Now(), time.NewTicker(50*time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return nil
				case <-tick.C:
					speed := f.speed[p.link]
					if p.up {
						speed /= 10
					}
					moved(int64(time.Since(start).Seconds() * float64(speed)))
				}
			}
		},
	}
}

func (f *fake) play(game string) { f.mu.Lock(); f.game = game; f.mu.Unlock() }

var twoLinks = []Link{
	{Name: "WiFi", Kind: "wifi", Works: true, Gateway: "192.168.1.1"},
	{Name: "Phone", Kind: "phone", Works: true, Gateway: "172.20.10.1"},
}

// try runs a test in a bubble where time is fake.
func try(t *testing.T, f *fake, run func(b *Fusion)) {
	t.Helper()
	if f.links == nil {
		f.links = twoLinks
	}
	path := filepath.Join(t.TempDir(), "fusion.json")
	synctest.Test(t, func(t *testing.T) {
		b := newFusion(t.Context(), path, f.system())
		defer b.Close()
		run(b)
	})
}

func wantState(t *testing.T, b *Fusion, want State) {
	t.Helper()
	synctest.Wait()
	if got := b.Status().State; got != want {
		t.Fatalf("state %q, want %q", got, want)
	}
}

func TestOnAndOff(t *testing.T) {
	f := &fake{}
	try(t, f, func(b *Fusion) {
		if err := b.SetOn(true); err != nil {
			t.Fatal(err)
		}
		wantState(t, b, On)
		if !f.around {
			t.Error("the pings go through Net Fusion")
		}
		if err := b.SetOn(true); !errors.Is(err, ErrBusy) {
			t.Errorf("a second start: %v", err)
		}
		if err := b.SetOn(false); err != nil {
			t.Fatal(err)
		}
		wantState(t, b, Off)
		if err := b.Status().Err; err != nil || f.around || !f.helpers[0].closed {
			t.Errorf("after stopping: err %v, pings around %v, helper closed %v", err, f.around, f.helpers[0].closed)
		}
	})
}

func TestRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		f    *fake
		want error
	}{
		"vpn":      {&fake{vpn: true}, ErrVPN},
		"one link": {&fake{links: twoLinks[:1]}, ErrOneLink},
		"game":     {&fake{game: "VALORANT"}, &GameError{}},
	} {
		t.Run(name, func(t *testing.T) {
			try(t, c.f, func(b *Fusion) {
				err := b.SetOn(true)
				var playing *GameError
				if _, game := c.want.(*GameError); game && !errors.As(err, &playing) || !game && !errors.Is(err, c.want) {
					t.Errorf("got %v, want %v", err, c.want)
				}
				wantState(t, b, Off)
			})
		})
	}
}

func TestDeclined(t *testing.T) {
	try(t, &fake{err: ErrDeclined}, func(b *Fusion) {
		_ = b.SetOn(true)
		wantState(t, b, Off)
		if err := b.Status().Err; !errors.Is(err, ErrDeclined) {
			t.Errorf("got %v", err)
		}
	})
}

// Someone stops while Windows asks, starts again and then answers. The first
// helper mustn't become the one of the second start.
func TestStopWhileWindowsAsks(t *testing.T) {
	f := &fake{}
	try(t, f, func(b *Fusion) {
		f.hold = make(chan struct{})
		_ = b.SetOn(true)
		wantState(t, b, Asking)
		_ = b.SetOn(false)
		wantState(t, b, Off)
		first := f.hold
		f.mu.Lock()
		f.hold = make(chan struct{})
		f.mu.Unlock()
		_ = b.SetOn(true)
		wantState(t, b, Asking)
		close(first)
		wantState(t, b, Asking)
		if !f.helpers[0].closed {
			t.Error("the first helper still runs")
		}
		close(f.hold)
		wantState(t, b, On)
		if f.helpers[1].closed {
			t.Error("the second helper is closed")
		}
	})
}

func TestNoStartWhileTheOldOneCleansUp(t *testing.T) {
	f := &fake{}
	try(t, f, func(b *Fusion) {
		f.closing = make(chan struct{})
		_ = b.SetOn(true)
		wantState(t, b, On)
		stopped := make(chan struct{})
		go func() { _ = b.SetOn(false); close(stopped) }()
		synctest.Wait()
		if err := b.SetOn(true); !errors.Is(err, ErrBusy) {
			t.Errorf("got %v, want busy", err)
		}
		close(f.closing)
		<-stopped
		if err := b.SetOn(true); err != nil {
			t.Errorf("after that: %v", err)
		}
		wantState(t, b, On)
	})
}

func TestPausesForAGame(t *testing.T) {
	f := &fake{}
	try(t, f, func(b *Fusion) {
		_ = b.SetOn(true)
		wantState(t, b, On)
		f.play("CS2")
		time.Sleep(gameEvery + time.Second)
		wantState(t, b, Paused)
		if g := b.Status().Game; g != "CS2" {
			t.Errorf("paused for %q", g)
		}
		f.helpers[0].report(report{On: true, Links: twoLinks}) // Sent just before.
		wantState(t, b, Paused)
		f.play("")
		time.Sleep(calmAfter - 2*gameEvery)
		wantState(t, b, Paused)
		time.Sleep(3 * gameEvery)
		wantState(t, b, On)
		want := []order{{On: true}, {}, {On: true}}
		got := slices.DeleteFunc(slices.Clone(f.helpers[0].orders), func(o order) bool { return o.Note })
		if !reflect.DeepEqual(got, want) {
			t.Errorf("orders %v, want %v", got, want)
		}
	})
}

func TestHelperDies(t *testing.T) {
	f := &fake{}
	try(t, f, func(b *Fusion) {
		_ = b.SetOn(true)
		wantState(t, b, On)
		f.helpers[0].gone()
		wantState(t, b, Off)
		if err := b.Status().Err; !errors.Is(err, ErrStopped) || f.around {
			t.Errorf("err %v, pings around %v", err, f.around)
		}
	})
}

func TestHelperCannotStart(t *testing.T) {
	f := &fake{}
	try(t, f, func(b *Fusion) {
		_ = b.SetOn(true)
		wantState(t, b, On)
		f.helpers[0].report(report{Err: "no driver"})
		wantState(t, b, Off)
		if err := b.Status().Err; err == nil || err.Error() != "no driver" || !f.helpers[0].closed || f.around {
			t.Errorf("err %v, closed %v, pings around %v", err, f.helpers[0].closed, f.around)
		}
		if err := b.SetOn(true); err != nil {
			t.Errorf("start again: %v", err)
		}
		synctest.Wait()
	})
}

func TestSpeedTest(t *testing.T) {
	f := &fake{speed: map[string]int64{"WiFi": 10_000_000, "Phone": 5_000_000, together: 14_000_000}}
	try(t, f, func(b *Fusion) {
		if err := b.StartTest(); err != nil {
			t.Fatal(err)
		}
		if err := b.StartTest(); !errors.Is(err, ErrBusy) {
			t.Errorf("a second test: %v", err)
		}
		time.Sleep(testFor / 2)
		if got := b.Status().Test; !got.Running || got.Step != "WiFi" || got.Now < 75 || got.Now > 85 {
			t.Errorf("halfway: %+v", got)
		}
		time.Sleep(7 * testFor)
		got := b.Status().Test
		near := func(a, b float64) bool { return a > b*.95 && a < b*1.05 }
		if got.Running || got.Live || len(got.Alone) != 2 || !near(got.Best().Mbps, 80) || got.Best().Name != "WiFi" || !near(got.Together, 112) || !near(got.BestUp(), 8) || !near(got.TogetherUp, 11.2) {
			t.Errorf("result: %+v", got)
		}
		if again := newFusion(b.ctx, b.path, b.sys).Status().Test; !again.At.Equal(got.At) || again.Together != got.Together {
			t.Errorf("after a restart: %+v", again)
		}
	})
}

func TestSameLine(t *testing.T) {
	if SameLine(twoLinks) || SameLine([]Link{{Gateway: ""}, {Gateway: ""}}) {
		t.Error("different routers count as one")
	}
	if !SameLine([]Link{{Gateway: "192.168.1.1"}, {Gateway: "192.168.1.1"}}) {
		t.Error("the same router isn't noticed")
	}
}

// The helper needs the speeds to keep uploads off a slow connection, but not
// those of another network with the same name.
func TestHelperGetsTheSpeeds(t *testing.T) {
	f := &fake{}
	try(t, f, func(b *Fusion) {
		b.test = Test{Alone: []Measured{{Name: "WiFi", Kind: "wifi", Mbps: 300, Up: 200}, {Name: "Phone", Kind: "wifi", Up: 8}}}
		b.Status()
		_ = b.SetOn(true)
		wantState(t, b, On)
		if got := f.helpers[0].orders[0].Speeds; !reflect.DeepEqual(got, map[string]speed{"WiFi": {300, 200}}) {
			t.Errorf("got %v", got)
		}
	})
}

// A test that's refused halfway changes nothing but the message.
func TestARefusedSpeedTestKeepsTheLastResult(t *testing.T) {
	f := &fake{speed: map[string]int64{"WiFi": 10_000_000, "Phone": 5_000_000}}
	try(t, f, func(b *Fusion) {
		b.test = Test{At: time.Now(), Alone: []Measured{{Name: "WiFi", Mbps: 90}}, Together: 120}
		f.refuse = &traffic.BusyError{Until: time.Now().Add(40 * time.Minute)}
		if err := b.StartTest(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(7 * testFor)
		got := b.Status().Test
		if got.Running || got.Together != 120 || got.Best().Mbps != 90 || got.Err == "" || got.Again.IsZero() {
			t.Errorf("got %+v", got)
		}
		if err := b.StartTest(); !errors.Is(err, ErrTestBreak) {
			t.Errorf("too early: %v", err)
		}
		f.refuse = nil
		f.speed[together] = 14_000_000
		time.Sleep(40 * time.Minute)
		if err := b.StartTest(); err != nil {
			t.Errorf("after the break: %v", err)
		}
		time.Sleep(7 * testFor)
		if got := b.Status().Test; got.Err != "" || got.Together == 120 {
			t.Errorf("after the break: %+v", got)
		}
	})
}

func TestAGameEndsTheSpeedTest(t *testing.T) {
	for _, on := range []bool{false, true} {
		f := &fake{speed: map[string]int64{"WiFi": 10_000_000, "Phone": 5_000_000, together: 14_000_000}}
		try(t, f, func(b *Fusion) {
			if on {
				_ = b.SetOn(true)
				wantState(t, b, On)
			}
			if err := b.StartTest(); err != nil {
				t.Fatal(err)
			}
			time.Sleep(2 * time.Second)
			f.play("CS2")
			time.Sleep(2 * time.Second)
			synctest.Wait()
			if got := b.Status().Test; got.Running || !strings.Contains(got.Err, "CS2") || !got.At.IsZero() {
				t.Errorf("on %v: %+v", on, got)
			}
		})
	}
}

// Off halfway, the rest would be measured without Net Fusion.
func TestStoppingEndsTheSpeedTest(t *testing.T) {
	f := &fake{speed: map[string]int64{"WiFi": 10_000_000}}
	try(t, f, func(b *Fusion) {
		_ = b.SetOn(true)
		wantState(t, b, On)
		_ = b.StartTest()
		time.Sleep(time.Second)
		_ = b.SetOn(false)
		synctest.Wait()
		if got := b.Status().Test; got.Running || got.Err == "" || !got.At.IsZero() {
			t.Errorf("got %+v", got)
		}
	})
}

func TestNoSpeedTestOfAVPN(t *testing.T) {
	try(t, &fake{vpn: true}, func(b *Fusion) {
		if err := b.StartTest(); !errors.Is(err, ErrVPN) {
			t.Errorf("got %v", err)
		}
	})
}

// A phone that's plugged in later needs its speed too.
func TestAConnectionThatJoinsGetsItsSpeed(t *testing.T) {
	f := &fake{links: []Link{twoLinks[0], {Name: "Cable", Kind: "ethernet", Works: true}}}
	try(t, f, func(b *Fusion) {
		b.test = Test{Alone: []Measured{{Name: "WiFi", Kind: "wifi", Mbps: 300, Up: 200}, {Name: "Phone", Kind: "phone", Mbps: 40, Up: 8}}}
		_ = b.SetOn(true)
		wantState(t, b, On)
		f.mu.Lock()
		f.links = append(slices.Clone(f.links), twoLinks[1])
		f.mu.Unlock()
		f.helpers[0].report(report{On: true, Links: f.links})
		orders := f.helpers[0].orders
		if got := orders[len(orders)-1].Speeds; got["Phone"] != (speed{40, 8}) {
			t.Errorf("got %v", got)
		}
		if last := orders[len(orders)-1]; !last.Note || last.On {
			t.Errorf("%+v could turn it on during a game", last)
		}
		before := len(f.helpers[0].orders)
		f.helpers[0].report(report{On: true, Links: f.links})
		if len(f.helpers[0].orders) != before {
			t.Error("it sends them every second")
		}
	})
}

// The Connection page has to know before the network is gone, and when it's on
// again after that.
func TestSaysWhenItSwitches(t *testing.T) {
	f := &fake{}
	try(t, f, func(b *Fusion) {
		var n atomic.Int32
		b.OnSwitch(func() { n.Add(1) })
		want := func(what string, more int32) {
			t.Helper()
			synctest.Wait()
			if got := n.Swap(0); got < more {
				t.Errorf("%s: told %d times, want %d", what, got, more)
			}
		}
		if err := b.SetOn(true); err != nil {
			t.Fatal(err)
		}
		want("on", 2)
		f.play("VALORANT")
		time.Sleep(2 * gameEvery)
		want("a game starts", 1)
		f.play("")
		time.Sleep(calmAfter + 2*gameEvery)
		want("the game ended", 2)
		if err := b.SetOn(false); err != nil {
			t.Fatal(err)
		}
		want("off", 1)
	})
}
