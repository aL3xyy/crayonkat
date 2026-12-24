package connection

import (
	"net/netip"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
)

func TestMeter(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	type reading struct {
		card    uint32
		in, out uint64
		ok      bool
		after   time.Duration // Since the start.
	}
	first := reading{7, 1_000_000, 500_000, true, 0}
	for _, tt := range []struct {
		name string
		then reading
		want Speed
	}{
		{"one second", reading{7, 11_000_000, 1_000_000, true, time.Second}, Speed{Down: 80, Up: 4, Known: true}},
		{"a late reading", reading{7, 11_000_000, 1_000_000, true, 2 * time.Second}, Speed{Down: 40, Up: 2, Known: true}},
		{"nothing moved", reading{7, 1_000_000, 500_000, true, time.Second}, Speed{Known: true}},
		{"another adapter", reading{8, 11_000_000, 1_000_000, true, time.Second}, Speed{}},
		{"counter started over", reading{7, 10, 1_000_000, true, time.Second}, Speed{}},
		{"after sleep", reading{7, 11_000_000, 1_000_000, true, time.Hour}, Speed{}},
		{"clock set back", reading{7, 11_000_000, 1_000_000, true, -time.Second}, Speed{}},
		{"adapter gone", reading{7, 0, 0, false, time.Second}, Speed{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var m meter
			if got := m.next(first.card, first.in, first.out, first.ok, start); got != (Speed{}) {
				t.Errorf("a speed from one reading: %+v", got)
			}
			r := tt.then
			if got := m.next(r.card, r.in, r.out, r.ok, start.Add(r.after)); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestWatchSpeed(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		n.set(func() { n.moving = Speed{Down: 80, Up: 8} })
		time.Sleep(20 * time.Second)
		if got := w.Status().Speed; got != (Speed{Down: 80, Up: 8, Known: true}) {
			t.Errorf("at home: %+v", got)
		}
		n.set(func() { n.routerErr = ping.ErrNoNetwork })
		time.Sleep(20 * time.Second)
		if got := w.Status().Speed; got.Known {
			t.Errorf("no network: %+v", got)
		}
		n.set(func() { n.routerErr = nil })
		time.Sleep(20 * time.Second)
		if got := w.Status().Speed; !got.Known {
			t.Error("not back with the network")
		}
		if err := w.SetOn(false); err != nil {
			t.Fatal(err)
		}
		if got := w.Status().Speed; got.Known {
			t.Errorf("turned off: %+v", got)
		}
	})
}

// A download that fills the line makes every ping wait. That's not the
// provider's fault.
func TestWatchLineBusy(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		want := func(when string, after time.Duration, cause Cause, busy bool) {
			t.Helper()
			time.Sleep(after)
			if s := w.Status(); s.Verdict.Cause != cause || s.Busy != busy {
				t.Errorf("%s: %v, busy %v", when, s.Verdict, s.Busy)
			}
		}
		n.set(func() { n.moving = Speed{Down: 300, Up: 5} })
		want("a download that slows nothing down", time.Minute, Fine, true)
		n.set(func() { n.shaky = true })
		want("a download that does", time.Minute, LineBusy, true)
		// The pings from before are still in the numbers for 30 seconds.
		n.set(func() { n.shaky, n.moving = false, Speed{} })
		want("just done", 15*time.Second, LineBusy, true)
		want("done", time.Minute, Fine, false)
		n.set(func() { n.shaky, n.moving = true, Speed{Up: 6} })
		want("an upload", time.Minute, LineBusy, true)
		none := map[netip.Addr]bool{internetHosts[0]: true, internetHosts[1]: true, mumbai: true}
		n.set(func() { n.shaky, n.dead = false, none })
		want("an outage in the middle of it", 20*time.Second, Provider, false)
		// The lost pings are still in the numbers, and the upload goes on.
		n.set(func() { n.dead = nil })
		want("right after the outage", 12*time.Second, Provider, false)
		n.set(func() { n.moving = Speed{} })
		want("quiet again", time.Minute, Fine, false)
		n.set(func() { n.shaky, n.moving = true, Speed{Down: 1, Up: .5} })
		want("slow without a download", 2*time.Minute, Provider, false)
		n.set(func() { n.moving = Speed{Down: 300} })
		want("it was slow before the download", time.Minute, Provider, false)
		// Good in between, so what comes after is about the download.
		n.set(func() { n.shaky = false })
		want("good during the download", time.Minute, Fine, true)
		n.set(func() { n.shaky = true })
		want("then the line is full", time.Minute, LineBusy, true)
	})
}

// The checkup fills the line while no pings are judged, so what it moved says
// nothing about them.
func TestWatchBusyNotFromCheckup(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		time.Sleep(time.Minute + 500*time.Millisecond) // In between two readings.
		pause := func(on bool) { w.mu.Lock(); w.paused = on; w.mu.Unlock() }
		pause(true)
		n.set(func() { n.moving = Speed{Down: 300} })
		time.Sleep(8 * time.Second)
		if got := w.Status(); !got.Speed.Known || got.Speed.Down < 299 {
			t.Errorf("the speed isn't shown during the checkup: %+v", got.Speed)
		}
		// The next reading is still about the end of the checkup.
		pause(false)
		time.Sleep(time.Second)
		n.set(func() { n.moving = Speed{} })
		time.Sleep(time.Second)
		if w.Status().Busy {
			t.Error("busy because of the checkup")
		}
	})
}
