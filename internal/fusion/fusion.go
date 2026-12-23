// Package fusion uses all internet connections of this machine at once, like
// WiFi, a cable and a phone. The engine is net-merge's, see internal/netmerge.
//
// Changing where Windows sends traffic needs admin rights, and CrayonKat has
// none. So a second copy of it does that part, the helper, and Windows asks
// before it starts. It gets its orders over a local connection. When that
// ends, for whatever reason, it puts everything back and stops.
package fusion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
)

// HelperFlag comes before the helper's one argument.
const HelperFlag = "-fusion-helper"

// State is what Net Fusion does right now.
type State string

const (
	Off      State = "off"
	Asking   State = "asking"   // Windows asks if the helper may start.
	Starting State = "starting" // The helper sets up its adapter.
	On       State = "on"
	Paused   State = "paused" // A game runs.
)

// Link is one connection to the internet.
type Link struct {
	Name    string  `json:"name"`
	Kind    string  `json:"kind"` // wifi, ethernet, phone or network
	Works   bool    `json:"works"`
	Down    float64 `json:"down"` // Mbit/s right now, of all programs.
	Up      float64 `json:"up"`
	Flows   int64   `json:"flows"` // What Net Fusion has open there.
	IP      string  `json:"ip"`
	Gateway string  `json:"gateway"`
}

// Status is everything the page shows.
type Status struct {
	Supported bool
	State     State
	Links     []Link
	Game      string // It's paused for this one.
	Err       error  // Why it stopped or didn't start.
	Test      Test
}

var (
	// ErrDeclined means someone clicked No when Windows asked.
	ErrDeclined = errors.New("windows needs your permission to change where traffic goes. Press Start again and click Yes")
	// ErrVPN means a VPN has the traffic already.
	ErrVPN = errors.New("a VPN is on, like Cloudflare WARP. Turn it off first, then press Start")
	// ErrOneLink means there's nothing to combine.
	ErrOneLink = errors.New("there's only one connection. Plug in your phone with USB tethering on, or join a second network")
	// ErrBusy means it does something else already.
	ErrBusy = errors.New("CrayonKat is still working on the last change. Try again in a moment")
	// ErrTestBreak means the test server said when to come back.
	ErrTestBreak = errors.New("the test server has had too many tests from this network. Try again later")
	// ErrStopped means the helper ended by itself.
	ErrStopped = errors.New("combining your connections stopped. Your normal connection is back. Details are in crayonkat.log")
)

// GameError means a game runs. Switching would cut its connection.
type GameError struct{ Game string }

func (e *GameError) Error() string {
	return "close " + e.Game + " first. Switching now would interrupt its connection"
}

const (
	gameEvery = 5 * time.Second
	// calmAfter is how long no game has to run before Net Fusion comes back.
	calmAfter = 30 * time.Second
)

// helper is the other copy, while it runs.
type helper interface {
	Send(order) error
	Close() // Waits until it's gone.
}

// system is what differs between Windows and tests.
type system struct {
	links func() ([]Link, error)
	// start asks Windows, and returns when the helper answered. Its reports go
	// to report, and gone runs when it ended.
	start func(ctx context.Context, report func(report), gone func()) (helper, error)
	vpn   func() bool
	games func() ([]string, error)
	// around sends CrayonKat's own pings past Net Fusion, or not anymore with false.
	around func(yes bool)
	fill   func(ctx context.Context, p part, moved func(int64)) error
}

// order goes to the helper, a line of JSON.
type order struct {
	On   bool `json:"on"`
	Quit bool `json:"quit,omitempty"`
	// Note only brings the speeds. It must not turn anything on: a game may
	// have started since it was written.
	Note bool `json:"note,omitempty"`
	// Speeds is how fast each connection is, as far as that was measured.
	Speeds map[string]speed `json:"speeds,omitempty"`
}

// speed is in Mbit/s.
type speed struct {
	Down float64 `json:"down"`
	Up   float64 `json:"up"`
}

// report comes from the helper, a line of JSON.
type report struct {
	On    bool   `json:"on"`
	Links []Link `json:"links,omitempty"`
	Err   string `json:"err,omitempty"`
	Log   string `json:"log,omitempty"`
}

// Fusion is the switch and everything about it.
type Fusion struct {
	sys  *system // Nil where it doesn't work.
	path string
	ctx  context.Context
	done sync.WaitGroup

	mu       sync.Mutex
	state    State
	err      error
	help     helper
	closing  int // Old helpers that still put things back.
	run      int // Counts the starts, so news of an old helper are left out.
	links    []Link
	linksAt  time.Time
	game     string
	lastGame time.Time
	test     Test
	testing  bool
	endTest  context.CancelCauseFunc // Ends a running test, nil without one.

	pings    sync.Mutex // Held while the way of the pings changes.
	onSwitch func()
}

// OnSwitch sets what runs around every moment the network is gone. Call it before
// anything else.
func (f *Fusion) OnSwitch(fn func()) { f.onSwitch = fn }

func newFusion(ctx context.Context, path string, sys *system) *Fusion {
	f := &Fusion{sys: sys, path: path, ctx: ctx, state: Off, onSwitch: func() {}}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &f.test)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		f.test = Test{}
		slog.Warn("last Net Fusion speed test unreadable", "file", path, "err", err)
	}
	return f
}

// linksEvery is how old the connections may be. Only while someone looks.
const linksEvery = time.Second

// Status is for the page. Off, it looks at the connections itself.
func (f *Fusion) Status() Status {
	if f.sys == nil {
		return Status{State: Off}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state != On && time.Since(f.linksAt) >= linksEvery {
		links, err := f.sys.links()
		if err != nil {
			slog.Warn("list the connections for Net Fusion", "err", err)
		} else {
			f.links = links
		}
		f.linksAt = time.Now()
	}
	return Status{Supported: true, State: f.state, Links: append([]Link(nil), f.links...), Game: f.game, Err: f.err, Test: f.test.copy()}
}

// SetOn starts Net Fusion or stops it. Starting goes on after it returned.
func (f *Fusion) SetOn(on bool) error {
	if f.sys == nil {
		return errors.ErrUnsupported
	}
	if !on {
		return f.stop()
	}
	if game := f.playing(); game != "" {
		return &GameError{game}
	}
	if f.sys.vpn() {
		return ErrVPN
	}
	if links, err := f.sys.links(); err != nil {
		return fmt.Errorf("list the connections: %w", err)
	} else if len(links) < 2 {
		return ErrOneLink
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ctx.Err() != nil {
		return f.ctx.Err()
	}
	if f.state != Off || f.testing || f.help != nil || f.closing > 0 {
		return ErrBusy
	}
	f.state, f.err, f.game = Asking, nil, ""
	f.run++
	run := f.run
	f.done.Go(func() { f.start(run) })
	return nil
}

func (f *Fusion) start(run int) {
	h, err := f.sys.start(f.ctx, func(r report) { f.heard(run, r) }, func() { f.gone(run) })
	f.mu.Lock()
	if run != f.run || f.ctx.Err() != nil { // Stopped while Windows asked.
		if run == f.run {
			f.state = Off
		}
		f.mu.Unlock()
		if err == nil {
			h.Close()
		}
		return
	}
	if err != nil {
		f.state, f.err = Off, err
		f.mu.Unlock()
		slog.Warn("start Net Fusion", "err", err)
		return
	}
	f.help, f.state = h, Starting
	o := order{On: true, Speeds: f.speeds()}
	f.mu.Unlock()
	f.sendPings()
	f.onSwitch()
	if err := h.Send(o); err != nil {
		slog.Error("tell the Net Fusion helper to start", "err", err)
	}
	f.done.Go(func() { f.watchGames(run) })
}

func (f *Fusion) stop() error {
	f.mu.Lock()
	h := f.help
	f.help, f.state, f.game, f.err = nil, Off, "", nil
	if h != nil {
		f.stopTest(errSwitched)
	}
	f.run++
	if h != nil {
		f.closing++
	}
	f.mu.Unlock()
	if h != nil {
		f.closeHelper(h)
		slog.Info("Net Fusion off")
	}
	return nil
}

// closeHelper waits until h has put everything back. f.closing counts it, so
// no new one starts meanwhile.
func (f *Fusion) closeHelper(h helper) {
	f.onSwitch()
	h.Close()
	f.mu.Lock()
	f.closing--
	f.mu.Unlock()
	f.sendPings()
}

// sendPings sends CrayonKat's own pings past Net Fusion while there's a helper.
func (f *Fusion) sendPings() {
	f.pings.Lock()
	defer f.pings.Unlock()
	f.mu.Lock()
	yes := f.help != nil
	f.mu.Unlock()
	f.sys.around(yes)
}

// Close stops Net Fusion and waits until traffic goes the normal way again.
func (f *Fusion) Close() {
	if f.sys == nil {
		return
	}
	_ = f.stop()
	f.done.Wait()
}

// heard takes in what the helper says.
func (f *Fusion) heard(run int, r report) {
	if r.Log != "" {
		slog.Info("Net Fusion: " + r.Log)
		return
	}
	f.mu.Lock()
	if run != f.run {
		f.mu.Unlock()
		return
	}
	if r.Err != "" {
		h := f.help
		f.help, f.state, f.err = nil, Off, errors.New(r.Err)
		f.run++
		if h != nil {
			f.closing++
			// Not here: this is the goroutine that hears the helper end.
			f.done.Go(func() { f.closeHelper(h) })
		}
		f.mu.Unlock()
		slog.Error("Net Fusion couldn't start", "err", r.Err)
		return
	}
	var h helper
	var switched bool
	o := order{Note: true}
	if r.On && f.state != Paused {
		joined := slices.ContainsFunc(r.Links, func(l Link) bool {
			return !slices.ContainsFunc(f.links, func(old Link) bool { return old.Name == l.Name && old.Kind == l.Kind })
		})
		if f.state != On {
			slog.Info("Net Fusion on", "connections", len(r.Links))
			switched = true
		}
		f.state, f.links, f.linksAt = On, r.Links, time.Now()
		if joined { // The helper doesn't know how fast that one is.
			h, o.Speeds = f.help, f.speeds()
		}
	}
	f.mu.Unlock()
	if switched {
		f.onSwitch() // Again: on a slow computer the network only changed just now.
	}
	if h != nil {
		if err := h.Send(o); err != nil {
			slog.Error("tell the Net Fusion helper the speeds", "err", err)
		}
	}
}

// gone runs when the helper ended without being told to.
func (f *Fusion) gone(run int) {
	f.mu.Lock()
	if run != f.run {
		f.mu.Unlock()
		return
	}
	f.help, f.state, f.game, f.err = nil, Off, "", ErrStopped
	f.stopTest(errSwitched)
	f.run++
	f.mu.Unlock()
	f.onSwitch()
	f.sendPings()
	slog.Error("the Net Fusion helper ended by itself")
}

// watchGames keeps Net Fusion off while a game runs. Every packet of a game would
// take a detour through this program, and it's never worth that. It switches
// while the game is still loading, because in a match it would cut the
// connection.
func (f *Fusion) watchGames(run int) {
	tick := time.NewTicker(gameEvery)
	defer tick.Stop()
	for {
		select {
		case <-f.ctx.Done():
			return
		case <-tick.C:
		}
		if !f.lookForGames(run, time.Now()) {
			return
		}
	}
}

// lookForGames says if it should look again.
func (f *Fusion) lookForGames(run int, now time.Time) bool {
	game := f.playing()
	f.mu.Lock()
	if run != f.run {
		f.mu.Unlock()
		return false
	}
	h, send := f.help, false
	var o order
	switch {
	case game != "" && f.state != Paused:
		f.state, f.game, f.lastGame, send = Paused, game, now, true
		f.stopTest(&GameError{game})
		slog.Info("Net Fusion paused for a game", "game", game)
	case game != "":
		f.game, f.lastGame = game, now
	case f.state == Paused && now.Sub(f.lastGame) >= calmAfter:
		f.state, f.game, send, o = Starting, "", true, order{On: true, Speeds: f.speeds()}
		slog.Info("the game ended, Net Fusion goes on")
	}
	f.mu.Unlock()
	// Every time: the address can change. It's right without Net Fusion too, so a
	// pause changes nothing.
	f.sendPings()
	if send {
		f.onSwitch()
		if err := h.Send(o); err != nil {
			slog.Error("tell the Net Fusion helper", "on", o.On, "err", err)
		}
	}
	return true
}

// speeds is what the last speed test said, for the connections that are still
// the same. "Wi-Fi" can be the router today and a phone tomorrow. The caller
// holds f.mu.
func (f *Fusion) speeds() map[string]speed {
	found := map[string]speed{}
	for _, m := range f.test.Alone {
		for _, l := range f.links {
			if l.Name == m.Name && l.Kind == m.Kind && m.Up > 0 {
				found[m.Name] = m.speed()
			}
		}
	}
	if len(found) == 0 {
		return nil
	}
	return found
}

func (m Measured) speed() speed { return speed{m.Mbps, m.Up} }

func (f *Fusion) playing() string {
	games, err := f.sys.games()
	if err != nil {
		slog.Warn("look for games for Net Fusion", "err", err)
	}
	if len(games) == 0 {
		return ""
	}
	return games[0]
}

// SameLine says if two of the connections go to the same router. They share
// what comes out of it, so together they aren't faster.
func SameLine(links []Link) bool {
	seen := map[string]bool{}
	for _, l := range links {
		if gw, err := netip.ParseAddr(l.Gateway); err != nil || gw.IsUnspecified() {
			continue
		}
		if seen[l.Gateway] {
			return true
		}
		seen[l.Gateway] = true
	}
	return false
}

func (f *Fusion) save(t Test) {
	data, err := json.Marshal(t)
	if err == nil {
		err = files.Replace(f.path, data)
	}
	if err != nil {
		slog.Warn("save the Net Fusion speed test", "err", err)
	}
}
