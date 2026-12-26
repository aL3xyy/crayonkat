package connection

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

// heard collects sessions. The watch tells them from its own goroutines.
type heardSessions struct {
	mu   sync.Mutex
	list []Session
}

func hearSessions(w *Watch) *heardSessions {
	h := &heardSessions{}
	w.OnSession(func(s Session) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.list = append(h.list, s)
	})
	return h
}

// told is how often it heard something.
func (h *heardSessions) told() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.list)
}

// ended are the ones that aren't going anymore.
func (h *heardSessions) ended() []Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(h.list), func(s Session) bool { return s.State == Going })
}

func (n *fakeNet) play(games ...string) { n.set(func() { n.games = games }) }

// pickedNow is the picked server and how many there are.
func pickedNow(w *Watch) (string, int) {
	s := w.Status()
	return s.Game.Server.ID, len(s.Servers)
}

func TestSession(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		h := hearSessions(w)
		time.Sleep(time.Minute)
		n.play("CS2")
		time.Sleep(10 * time.Second)
		if s := w.Status(); s.Playing != "CS2" || !s.Follow {
			t.Errorf("playing %q, follow %v", s.Playing, s.Follow)
		}
		time.Sleep(5 * time.Minute)
		if h.told() < 4 || len(h.ended()) != 0 {
			t.Errorf("while playing: told %d times, ended %+v", h.told(), h.ended())
		}
		// One spike of three pings, and two lost ones.
		n.set(func() { n.far = map[netip.Addr]time.Duration{mumbai: 200 * time.Millisecond} })
		time.Sleep(3 * time.Second)
		n.set(func() { n.far = nil })
		time.Sleep(30 * time.Second)
		n.set(func() { n.dead[mumbai] = true })
		time.Sleep(2 * time.Second)
		n.set(func() { clear(n.dead) })
		time.Sleep(30 * time.Second)
		n.play()
		time.Sleep(20 * time.Second)
		got := h.ended()
		if len(got) != 1 {
			t.Fatalf("%d sessions, want 1: %+v", len(got), got)
		}
		s := got[0]
		length := s.End.Sub(s.Start)
		if s.State != Over || s.Game != "CS2" || s.Server != "cs2-mumbai" || s.Link != "cable" || length < 6*time.Minute || length > 6*time.Minute+20*time.Second {
			t.Errorf("session = %+v, %v long", s, length)
		}
		if s.Spikes != 1 || s.Lost < 1 || s.Lost > 3 || s.Highest != 200*time.Millisecond {
			t.Errorf("%d spikes, %d lost, worst %v", s.Spikes, s.Lost, s.Highest)
		}
		// Every second once: none left out, none twice.
		if seconds := int(length/time.Second) + 1; s.Measured != seconds {
			t.Errorf("%d pings in %d seconds", s.Measured, seconds)
		}
		if p := w.Status().Playing; p != "" {
			t.Errorf("still playing %q", p)
		}
	})
}

func TestSessionShortOrInterrupted(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		h := hearSessions(w)
		time.Sleep(2 * time.Second) // Between two looks, so it's clear how many miss it.
		n.play("CS2")
		time.Sleep(40 * time.Second)
		n.play()
		time.Sleep(30 * time.Second)
		if h.told() != 0 {
			t.Error("40 seconds made a session")
		}
		// Missing in a single look.
		n.play("CS2")
		time.Sleep(2 * time.Minute)
		n.play()
		time.Sleep(lookForGames)
		n.play("CS2")
		time.Sleep(time.Minute)
		if got := h.ended(); len(got) != 0 {
			t.Errorf("one missed look ended it: %+v", got)
		}
		if err := w.SetOn(false); err != nil {
			t.Fatal(err)
		}
		if got := h.ended(); len(got) != 1 || got[0].State != Unseen {
			t.Errorf("after Stop: %+v", got)
		}
	})
}

// The game was open before and after, but nobody played in between.
func TestSessionSleep(t *testing.T) {
	for name, jump := range map[string]time.Duration{"sleep": 8 * time.Hour, "short sleep": 10 * time.Minute, "clock set back": -time.Hour} {
		t.Run(name, func(t *testing.T) {
			onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
				if err := w.SetOn(false); err != nil {
					t.Fatal(err)
				}
				synctest.Wait() // Nobody reads the clock now.
				var ahead atomic.Int64
				w.now = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
				h := hearSessions(w)
				n.set(func() { n.link = ping.WiFi })
				if err := w.SetOn(true); err != nil {
					t.Fatal(err)
				}
				n.play("CS2")
				time.Sleep(3 * time.Minute)
				ahead.Store(int64(jump))
				time.Sleep(2 * time.Minute)
				slow := 150 * time.Millisecond
				n.set(func() { n.far = map[netip.Addr]time.Duration{homeRouter: slow, first: slow, mumbai: slow} })
				time.Sleep(3 * time.Second)
				n.set(func() { n.far = nil })
				time.Sleep(57 * time.Second)
				n.play()
				time.Sleep(20 * time.Second)
				got := h.ended()
				if len(got) != 2 || got[0].State != Unseen || got[1].State != Over {
					t.Fatalf("sessions = %+v", got)
				}
				if got[1].Causes != (SpikeCauses{WiFi: 1}) {
					t.Errorf("a spike after it: %+v", got[1].Causes)
				}
				for _, s := range got {
					if length := s.End.Sub(s.Start); length > 3*time.Minute+10*time.Second || length < 2*time.Minute+45*time.Second {
						t.Errorf("%v long", length)
					}
					// The last ones before the sleep must be in there.
					if seconds := int(s.End.Sub(s.Start)/time.Second) + 1; s.Measured < seconds-1 {
						t.Errorf("%d pings in %d seconds", s.Measured, seconds)
					}
				}
			})
		})
	}
}

func TestGameAddsItsServer(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		if err := w.Remove("cs2-mumbai"); err != nil {
			t.Fatal(err)
		}
		if err := w.Add("cs2-mumbai"); err != nil { // Added by hand: not skipped anymore.
			t.Fatal(err)
		}
		n.set(func() { n.far = map[netip.Addr]time.Duration{mumbai: 60 * time.Millisecond} })
		c := w.known.(*fakeCatalog)
		c.mu.Lock()
		c.list = append(c.list,
			servers.Server{ID: "tf2-mumbai", Game: "TF2", Addresses: []netip.Addr{mumbai}},
			servers.Server{ID: "tf2-singapore", Game: "TF2", Addresses: []netip.Addr{singapore}})
		c.mu.Unlock()
		h := hearSessions(w)
		n.play("TF2")
		time.Sleep(30 * time.Second)
		if id, count := pickedNow(w); id != "tf2-singapore" || count != 2 {
			t.Fatalf("picked %q of %d, want the nearest one", id, count)
		}
		time.Sleep(2 * time.Minute)
		// Another game goes back to its own server.
		n.play("CS2")
		time.Sleep(30 * time.Second)
		if id, count := pickedNow(w); id != "cs2-mumbai" || count != 2 {
			t.Errorf("picked %q of %d", id, count)
		}
		if got := h.ended(); len(got) != 1 || got[0].Game != "TF2" || got[0].Server != "tf2-singapore" || got[0].Average != 20*time.Millisecond {
			t.Errorf("sessions = %+v", got)
		}
		// Taken off by the player: it stays off.
		if err := w.Remove("tf2-singapore"); err != nil {
			t.Fatal(err)
		}
		n.play("TF2")
		time.Sleep(3 * time.Minute)
		if id, count := pickedNow(w); id != "cs2-mumbai" || count != 1 {
			t.Errorf("came back: %q of %d", id, count)
		}
	})
}

// No WiFi yet when the game starts.
func TestGameAddsItsServerLater(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		c := w.known.(*fakeCatalog)
		c.mu.Lock()
		c.list = append(c.list, servers.Server{ID: "tf2-singapore", Game: "TF2", Addresses: []netip.Addr{singapore}})
		c.mu.Unlock()
		n.set(func() { n.dead[singapore] = true })
		n.play("TF2")
		time.Sleep(50 * time.Second)
		if _, count := pickedNow(w); count != 1 {
			t.Fatal("added one that doesn't answer")
		}
		n.set(func() { clear(n.dead) })
		time.Sleep(time.Minute)
		if id, _ := pickedNow(w); id != "tf2-singapore" {
			t.Errorf("picked %q", id)
		}
	})
}

// A click while playing wins, and is remembered for the next time.
func TestPickWhilePlaying(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		h := hearSessions(w)
		if err := w.Add("cs2-singapore"); err != nil {
			t.Fatal(err)
		}
		n.play("CS2")
		time.Sleep(2 * time.Minute)
		if id, _ := pickedNow(w); id != "cs2-mumbai" {
			t.Fatalf("switched away from the picked one, to %q", id)
		}
		if err := w.Pick("cs2-singapore"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		if id, _ := pickedNow(w); id != "cs2-singapore" {
			t.Errorf("switched back to %q", id)
		}
		n.play()
		time.Sleep(20 * time.Second)
		got := h.ended()
		if len(got) != 2 || got[0].Server != "cs2-mumbai" || got[1].Server != "cs2-singapore" {
			t.Fatalf("want one session for each server: %+v", got)
		}
		again := New(w.path, w.known)
		if again.saved.Last["CS2"] != "cs2-singapore" {
			t.Errorf("remembered %v", again.saved.Last)
		}
	})
}

func TestFollowOff(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		h := hearSessions(w)
		n.play("CS2")
		time.Sleep(2 * time.Minute)
		if err := w.SetFollow(false); err != nil {
			t.Fatal(err)
		}
		if got := h.ended(); len(got) != 1 {
			t.Errorf("turned off: %+v", got)
		}
		time.Sleep(2 * time.Minute)
		if s := w.Status(); s.Follow || s.Playing != "" {
			t.Errorf("still looks: %+v", s)
		}
		if New(w.path, w.known).Status().Follow {
			t.Error("on again after a restart")
		}
	})
}

// withTF2 puts another game into the list to choose from.
func withTF2(w *Watch) {
	c := w.known.(*fakeCatalog)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = append(c.list, servers.Server{ID: "tf2-singapore", Game: "TF2", Addresses: []netip.Addr{singapore}})
}

// Each try to save can wait for a blocked file, and no ping is written down
// meanwhile. So a game that runs for hours can't try it at every look.
func TestGameServerNotSaved(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		withTF2(w)
		if err := w.Add("tf2-singapore"); err != nil {
			t.Fatal(err)
		}
		if err := w.Pick("cs2-mumbai"); err != nil {
			t.Fatal(err)
		}
		// Its folder is missing. A blocked file would be waited for with the lock
		// held, and the fake time stands still while anyone waits for a lock.
		w.mu.Lock()
		w.path = filepath.Join(t.TempDir(), "missing", "connection.json")
		w.mu.Unlock()
		var log bytes.Buffer
		old := slog.Default()
		defer slog.SetDefault(old)
		slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
		tries := func() int {
			w.mu.Lock() // It's held while a try is logged.
			defer w.mu.Unlock()
			return strings.Count(log.String(), "switch to the server of a game")
		}

		n.play("TF2")
		time.Sleep(10 * time.Minute)
		if got := tries(); got != addTries {
			t.Errorf("tried %d times in 10 minutes, want %d", got, addTries)
		}

		// The next game gets its tries again, and one that works is enough.
		n.play()
		time.Sleep(30 * time.Second)
		n.play("TF2")
		time.Sleep(30 * time.Second)
		if err := os.Mkdir(filepath.Dir(w.path), 0o700); err != nil {
			t.Fatal(err)
		}
		time.Sleep(90 * time.Second)
		if id, _ := pickedNow(w); id != "tf2-singapore" {
			t.Errorf("picked %q once it could be saved", id)
		}
	})
}

// CS2 stays open in the background.
func TestTwoGames(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		withTF2(w)
		h := hearSessions(w)
		time.Sleep(2 * time.Second)
		n.play("CS2")
		time.Sleep(2 * time.Minute)
		n.play("CS2", "TF2")
		time.Sleep(time.Minute)
		if id, _ := pickedNow(w); w.Status().Playing != "TF2" || id != "tf2-singapore" {
			t.Errorf("playing %q on %q", w.Status().Playing, id)
		}
		// One look without CS2 doesn't make it the new one.
		n.play("TF2")
		time.Sleep(lookForGames)
		n.play("CS2", "TF2")
		time.Sleep(time.Minute)
		if got := w.Status().Playing; got != "TF2" {
			t.Errorf("playing %q after one missed look", got)
		}
		// Nobody looked for a while.
		w.mu.Lock()
		for g := range w.running {
			w.running[g] -= 30
		}
		w.mu.Unlock()
		time.Sleep(20 * time.Second)
		if got := w.Status().Playing; got != "TF2" {
			t.Errorf("playing %q after a gap", got)
		}
		n.play("CS2")
		time.Sleep(20 * time.Second)
		if id, _ := pickedNow(w); w.Status().Playing != "CS2" || id != "cs2-mumbai" {
			t.Errorf("back to %q on %q", w.Status().Playing, id)
		}
		if got := h.ended(); len(got) != 2 || got[0].Game != "CS2" || got[1].Game != "TF2" {
			t.Errorf("sessions = %+v", got)
		}
	})
}

func TestRemoveWhilePlaying(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		withTF2(w)
		h := hearSessions(w)
		// TF2 is first in the list, so it's what gets picked after a removal.
		for _, err := range []error{w.Remove("cs2-mumbai"), w.Add("tf2-singapore"), w.Add("cs2-mumbai"), w.Add("cs2-singapore"), w.Pick("cs2-mumbai")} {
			if err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(2 * time.Second)
		n.play("CS2")
		time.Sleep(2 * time.Minute)
		if err := w.Remove("cs2-mumbai"); err != nil {
			t.Fatal(err)
		}
		if got := h.ended(); len(got) != 1 || got[0].Server != "cs2-mumbai" || got[0].Measured != int(got[0].End.Sub(got[0].Start)/time.Second)+1 {
			t.Errorf("the first server: %+v", got)
		}
		time.Sleep(2 * time.Minute)
		if id, _ := pickedNow(w); id != "cs2-singapore" {
			t.Errorf("picked %q", id)
		}
		// None left, then one added by hand.
		if err := w.Remove("cs2-singapore"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		if id, count := pickedNow(w); id != "tf2-singapore" || count != 1 {
			t.Errorf("picked %q of %d", id, count)
		}
		if err := w.Add("cs2-mumbai"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		if id, _ := pickedNow(w); id != "cs2-mumbai" {
			t.Errorf("picked %q after adding one", id)
		}
	})
}

// Closed with a game open, and opened again on another WiFi. Also a clock
// that's corrected by two seconds, at every moment between two looks.
func TestSessionJumps(t *testing.T) {
	for after := range 5 {
		for _, jump := range []time.Duration{-2 * time.Second, time.Hour} {
			t.Run(fmt.Sprint(jump, " after ", after), func(t *testing.T) {
				onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
					if err := w.SetOn(false); err != nil {
						t.Fatal(err)
					}
					synctest.Wait() // Nobody reads the clock now.
					var ahead atomic.Int64
					w.now = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
					h := hearSessions(w)
					if err := w.SetOn(true); err != nil {
						t.Fatal(err)
					}
					n.play("CS2")
					time.Sleep(3*time.Minute + time.Duration(after)*time.Second + 900*time.Millisecond) // The router is next.
					ahead.Store(int64(jump))
					want := 1
					if jump > 0 {
						want = 2
						n.set(func() { n.router, n.link = cafeRouter, ping.WiFi })
						w.mu.Lock()
						w.looked = time.Time{} // Due right now.
						w.mu.Unlock()
					}
					time.Sleep(2 * time.Minute)
					n.play()
					time.Sleep(20 * time.Second)
					got := h.ended()
					if len(got) != want {
						t.Fatalf("%d sessions, want %d: %+v", len(got), want, got)
					}
					if got[0].Link != ping.Cable || jump > 0 && got[1].Link != ping.WiFi {
						t.Errorf("wrong network: %+v", got)
					}
					if s := got[0]; s.Measured < int(s.End.Sub(s.Start)/time.Second) {
						t.Errorf("%d pings in %v", s.Measured, s.End.Sub(s.Start))
					}
				})
			})
		}
	}
}

// The lost pings right before a new router belong to the session too.
func TestSessionNewRouter(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		h := hearSessions(w)
		time.Sleep(2 * time.Second)
		n.play("CS2")
		time.Sleep(2 * time.Minute)
		n.set(func() { n.router = cafeRouter })
		time.Sleep(2 * time.Minute)
		n.play()
		time.Sleep(20 * time.Second)
		got := h.ended()
		if len(got) != 1 {
			t.Fatalf("sessions = %+v", got)
		}
		seconds := int(got[0].End.Sub(got[0].Start)/time.Second) + 1
		if got[0].Measured < seconds-2 || got[0].Measured > seconds {
			t.Errorf("%d pings in %d seconds", got[0].Measured, seconds)
		}
	})
}
