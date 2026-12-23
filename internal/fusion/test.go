package fusion

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aL3xyy/crayonkat/internal/traffic"
)

// Test measures each connection alone, and then all of them together.
type Test struct {
	Running bool    `json:"-"`
	Step    string  `json:"-"` // The connection being measured, "" for all of them.
	Up      bool    `json:"-"` // It uploads right now.
	Now     float64 `json:"-"` // Mbit/s so far.
	Err     string  `json:"-"`
	// Again is when the test server takes the next test. Zero is now.
	Again time.Time `json:"-"`

	At       time.Time  `json:"at,omitzero"`
	Alone    []Measured `json:"alone,omitempty"`
	Together float64    `json:"together,omitempty"`
	// TogetherUp and the ones in Alone are 0 if a test from before it measured
	// uploads too.
	TogetherUp float64 `json:"together_up,omitempty"`
	Used       int64   `json:"used,omitempty"` // Bytes.
	// Live is true if Net Fusion was on, so it's what every program gets. Without
	// it, the test spread its own downloads the same way.
	Live bool `json:"live,omitempty"`
}

// Measured is one connection's speed in Mbit/s.
type Measured struct {
	Name string  `json:"name"`
	Kind string  `json:"kind"`
	Mbps float64 `json:"mbps"`
	Up   float64 `json:"up,omitempty"`
}

// BestUp is the fastest upload of one connection alone.
func (t Test) BestUp() float64 {
	best := 0.0
	for _, m := range t.Alone {
		best = max(best, m.Up)
	}
	return best
}

// Best is the fastest connection alone: what a download got before.
func (t Test) Best() Measured {
	var best Measured
	for _, m := range t.Alone {
		if m.Mbps > best.Mbps {
			best = m
		}
	}
	return best
}

func (t Test) copy() Test {
	t.Alone = slices.Clone(t.Alone)
	return t
}

const (
	testFor = 6 * time.Second
	// testWarmUp isn't counted. A download needs a moment to get to full speed.
	testWarmUp = 1500 * time.Millisecond
	// testMost is for each part of the test, in bytes.
	testMost = 200_000_000
	// testMostUp is the same for uploads, which count less and cost as much.
	testMostUp = 50_000_000
	// testStreams is for each connection. Every part of the test has as many
	// as all of them get together, or the last one would win by that alone.
	testStreams = 4
)

// TestMost is how much data a test of n connections may use.
func TestMost(n int) int64 { return int64(n+1) * (testMost + testMostUp) }

// together is the link name for all of them.
const together = ""

// part is one part of a speed test.
type part struct {
	link    string // together is all of them.
	speeds  map[string]speed
	up      bool
	live    bool // Net Fusion is on, so all of them is the way every program goes.
	streams int
	most    int64 // Bytes.
}

// errSwitched ends a test that Net Fusion was turned off under.
var errSwitched = errors.New("turned off during the test")

// stopTest ends a running test. The caller holds f.mu.
func (f *Fusion) stopTest(why error) {
	if f.endTest != nil {
		f.endTest(why)
	}
}

// StartTest starts a speed test. It goes on after it returned.
func (f *Fusion) StartTest() error {
	if f.sys == nil {
		return errors.ErrUnsupported
	}
	if game := f.playing(); game != "" {
		return &GameError{game}
	}
	s := f.Status()
	if s.State != On && f.sys.vpn() {
		return ErrVPN // It would measure the VPN.
	}
	var links []Link
	for _, l := range s.Links {
		if l.Works {
			links = append(links, l)
		}
	}
	if len(links) == 0 {
		return ErrOneLink
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Now().Before(f.test.Again) {
		return ErrTestBreak
	}
	if f.testing || f.state == Asking || f.state == Starting || f.ctx.Err() != nil {
		return ErrBusy
	}
	f.testing = true
	f.test.Running, f.test.Err, f.test.Now, f.test.Step = true, "", 0, links[0].Name
	live := f.state == On
	ctx, end := context.WithCancelCause(f.ctx)
	f.endTest = end
	f.done.Go(func() {
		defer end(nil)
		f.done.Go(func() { f.endForGames(ctx) })
		f.runTest(ctx, links, live)
	})
	return nil
}

// endForGames ends the test of ctx when a game starts. It fills the line, and
// that's the worst thing for a game.
func (f *Fusion) endForGames(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if game := f.playing(); game != "" {
			f.mu.Lock()
			f.stopTest(&GameError{game})
			f.mu.Unlock()
			return
		}
	}
}

func (f *Fusion) runTest(ctx context.Context, links []Link, live bool) {
	t := Test{Live: live}
	err := func() error {
		speeds := map[string]speed{}
		both := func(link string) (down, up float64, err error) {
			streams := testStreams * len(links)
			down, used, err := f.measure(ctx, part{link, speeds, false, live, streams, testMost})
			t.Used += used
			if err != nil {
				return 0, 0, err
			}
			up, used, err = f.measure(ctx, part{link, speeds, true, live, streams, testMostUp})
			t.Used += used
			return down, up, err
		}
		for _, l := range links {
			down, up, err := both(l.Name)
			if err != nil {
				return err
			}
			t.Alone = append(t.Alone, Measured{l.Name, l.Kind, down, up})
			speeds[l.Name] = speed{down, up}
		}
		if len(links) < 2 {
			t.Together, t.TogetherUp = t.Alone[0].Mbps, t.Alone[0].Up
			return nil
		}
		var err error
		t.Together, t.TogetherUp, err = both(together)
		return err
	}()
	f.mu.Lock()
	f.testing, f.endTest = false, nil
	if err != nil {
		slog.Warn("Net Fusion speed test", "err", err)
		f.test.Running, f.test.Step, f.test.Now = false, "", 0
		f.test.Err = "The test didn't finish, so you still see the last result. Check your internet connection."
		var (
			busy *traffic.BusyError
			game *GameError
		)
		switch {
		case errors.As(err, &game):
			f.test.Err = "The test stopped because you started " + game.Game + ". You still see the last result."
		case errors.Is(err, errSwitched):
			f.test.Err = "The test stopped because Net Fusion was turned off. You still see the last result."
		case errors.As(err, &busy):
			f.test.Err, f.test.Again = "Cloudflare limits how many tests you can run in an hour. You still see the last result.", busy.Until
		}
		f.mu.Unlock()
		return
	}
	t.At = time.Now()
	f.test = t
	f.save(t)
	var h helper
	if f.state == On {
		h = f.help
	}
	o := order{Note: true, Speeds: f.speeds()}
	f.mu.Unlock()
	if h != nil {
		if err := h.Send(o); err != nil {
			slog.Error("tell the Net Fusion helper the speeds", "err", err)
		}
	}
}

// measure downloads or uploads for a few seconds over one connection, or over all.
func (f *Fusion) measure(whole context.Context, p part) (mbps float64, used int64, err error) {
	f.mu.Lock()
	f.test.Step, f.test.Up, f.test.Now = p.link, p.up, 0
	f.mu.Unlock()
	ctx, cancel := context.WithTimeout(whole, testFor)
	defer cancel()
	var (
		moved atomic.Int64
		wg    sync.WaitGroup
		start = time.Now()
		ended = make(chan struct{})
	)
	wg.Go(func() {
		defer close(ended)
		err = f.sys.fill(ctx, p, func(n int64) { moved.Store(n) })
	})
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	from, since := int64(0), start
	for running := true; running; {
		select {
		case <-ended:
			running = false
		case <-tick.C:
		}
		now := time.Now()
		if from == 0 && now.Sub(start) >= testWarmUp {
			from, since = moved.Load(), now
			continue
		}
		if took := now.Sub(since).Seconds(); took >= 0.2 {
			mbps = float64(moved.Load()-from) * 8 / 1e6 / took
			f.mu.Lock()
			f.test.Now = mbps
			f.mu.Unlock()
		}
	}
	wg.Wait()
	used = moved.Load()
	switch {
	case whole.Err() != nil:
		return 0, used, context.Cause(whole)
	case err != nil:
		return 0, used, err
	case used == 0:
		return 0, 0, errors.New("nothing came back")
	}
	return mbps, used, nil
}
