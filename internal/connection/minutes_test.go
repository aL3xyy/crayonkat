package connection

import (
	"maps"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// heardMinutes adds up what's told, like the database does.
func heardMinutes(w *Watch) (total func(id string) (measured, lost int)) {
	all := map[string]map[int64]Ping{} // Under w.mu.
	w.OnMinute(func(m Minute) {
		for id, pings := range m.Pings {
			if all[id] == nil {
				all[id] = map[int64]Ping{}
			}
			for i, p := range pings {
				if p != NotMeasured {
					all[id][m.Start+int64(i)] = p
				}
			}
		}
	})
	return func(id string) (measured, lost int) {
		synctest.Wait()
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, p := range all[id] {
			measured++
			if p == Lost {
				lost++
			}
		}
		return measured, lost
	}
}

// Every second that was measured has to be handed over, whatever happens in
// between.
func TestWatchMinutes(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		total := heardMinutes(w)
		near := func(what, id string, want int) {
			t.Helper()
			if got, _ := total(id); got < want-2 || got > want+2 {
				t.Errorf("%s: %d seconds of %s, want about %d", what, got, id, want)
			}
		}
		time.Sleep(30 * time.Second)
		near("nothing is over yet", InternetID, 0)
		time.Sleep(3 * time.Minute)
		near("after 3 minutes", RouterID, 180)
		// Stopped in the middle of a minute, and on again in the same one.
		time.Sleep(10 * time.Second) // 3:40
		if err := w.SetOn(false); err != nil {
			t.Fatal(err)
		}
		near("stopped", "cs2-mumbai", 220)
		time.Sleep(5 * time.Second)
		if err := w.SetOn(true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Second) // 3:55
		if err := w.Remove("cs2-mumbai"); err != nil {
			t.Fatal(err)
		}
		near("removed", "cs2-mumbai", 230)
		// Another WiFi starts over, but what was measured stays.
		n.set(func() { n.dead[first], n.dead[second] = true, true })
		time.Sleep(70 * time.Second)
		n.set(func() { n.router = second })
		time.Sleep(15 * time.Second)
		if measured, lost := total(InternetID); measured < 290 || lost < 60 {
			t.Errorf("another router: %d seconds, %d lost", measured, lost)
		}
	})
}

// The laptop sleeps or the clock is changed in the middle of a minute. What was
// measured up to there must be handed over, and it has to go on right away.
func TestWatchMinutesClockJumps(t *testing.T) {
	for name, jump := range map[string]time.Duration{
		"short sleep":    2 * time.Minute,
		"sleep":          10*time.Minute + 20*time.Second, // Pushes out only a part.
		"long sleep":     8 * time.Hour,
		"back a bit":     -20 * time.Second,
		"back an hour":   -time.Hour,
		"back a few sec": -5 * time.Second,
	} {
		t.Run(name, func(t *testing.T) {
			onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
				if err := w.SetOn(false); err != nil {
					t.Fatal(err)
				}
				synctest.Wait() // Nobody reads the clock now.
				var ahead atomic.Int64
				w.now = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
				total := heardMinutes(w)
				if err := w.SetOn(true); err != nil {
					t.Fatal(err)
				}
				time.Sleep(170 * time.Second) // 2:50
				ahead.Store(int64(jump))
				time.Sleep(200 * time.Second)
				if err := w.SetOn(false); err != nil { // Hands over the rest.
					t.Fatal(err)
				}
				want := 370
				if jump < 0 && jump > -time.Minute {
					want += int(jump / time.Second) // Those come twice and count once.
				}
				for _, id := range []string{RouterID, InternetID, "cs2-mumbai"} {
					if got, _ := total(id); got < want-4 || got > want+1 {
						t.Errorf("%d seconds of %s, want %d", got, id, want)
					}
				}
			})
		})
	}
}

// Lost pings that turn out to be the host's fault are taken back. Taking off a
// server in between must not have saved them already.
func TestRemoveKeepsOthersOpen(t *testing.T) {
	w := newTestWatch(t, &fakeNet{})
	if err := w.Add("cs2-mumbai"); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(36030, 0)
	w.now = func() time.Time { return now }
	for i := range w.places {
		w.places[i].track.put(now.Unix(), Lost)
	}
	var got []string
	w.OnMinute(func(m Minute) { got = slices.AppendSeq(got, maps.Keys(m.Pings)) })
	if err := w.Remove("cs2-mumbai"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"cs2-mumbai"}) {
		t.Errorf("handed over %v", got)
	}
}

func TestRecent(t *testing.T) {
	onFakeTime(t, func(t *testing.T, w *Watch, n *fakeNet) {
		time.Sleep(90*time.Second + time.Second/2)
		synctest.Wait()
		pings, last := w.Recent("cs2-mumbai")
		if len(pings) != kept || time.Now().Unix()-last > 2 || Sum(pings).Measured < 88 || pings[kept-1] == NotMeasured {
			t.Errorf("%d pings up to %d, %+v", len(pings), last, Sum(pings))
		}
		if pings, _ := w.Recent("valorant-paris"); pings != nil {
			t.Error("knows a server nobody added")
		}
	})
}
