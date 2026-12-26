package connection

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

const (
	lookForGames = 5 * time.Second
	// goneAfter is how many looks in a row a game has to be missing.
	goneAfter = 2
	// lostSight is how many seconds without a look end a session: the
	// computer slept.
	lostSight = 60
	// shortest is how many seconds make a session. Less is a game that
	// crashed at the start, or was opened by accident.
	shortest = 60
	// addAgain and addTries are for when no server answers, like with WiFi
	// that isn't up yet. Also for when switching to the server can't be saved.
	addAgain = 60
	addTries = 5
	// spikeOver is how much more than usual a ping has to take to be a spike.
	spikeOver = 50 * time.Millisecond
	// usualOf is how many pings say what's usual.
	usualOf = 60
)

// Session is the time a game was open, and how its server did meanwhile. From
// outside, nobody can tell when a match in it starts.
type Session struct {
	Start  time.Time
	End    time.Time // The last time it was seen running.
	State  OutageState
	Game   string
	Server string    // Its ID. Empty if none was watched.
	Link   ping.Link // What the computer was connected with.
	Numbers
	Spikes int
	Causes SpikeCauses // Without the one that's still going on.
	Detour Detour      // Zero if there was none, or nobody could tell.
}

// playing is the game that's open now. The game is empty if there's none.
type playing struct {
	game        string
	start, seen int64 // The first and the last look that found it.
	gone        int   // Looks since then.
	saved       int64
	tried       int64 // When it last looked for a server to add.
	tries       int
	pickedAt    int64 // The same for switching to the one it has.
	pickTries   int
	wayAt       int64 // When the way was last checked, and the spikes until then.
	waySpikes   int
	detour      Detour

	server  string
	counted int64 // The last second in sum.
	sum     running
}

// running adds up pings as they come, for hours without keeping them.
type running struct {
	Numbers
	spikes         int
	answers, pairs int
	total, changes time.Duration
	before         time.Duration // 0 after a gap.
	usual          []time.Duration

	inSpike          bool
	spikeLen         int       // Seconds so far, also ones with a lost ping.
	spikeLink        ping.Link // When it started.
	router, internet nearby
	causes           SpikeCauses
}

// add takes one second: the ping to the server, and the ones to the router
// and the internet to compare a spike with.
func (r *running) add(server, router, internet Ping, link ping.Link) {
	r.router.see(router)
	r.internet.see(internet)
	spike, answered := r.addServer(server)
	switch {
	case spike && !r.inSpike:
		r.spikes++ // Three slow ones in a row are one.
		r.inSpike, r.spikeLen, r.spikeLink = true, 0, link
		r.router.startSpike()
		r.internet.startSpike()
	case answered && !spike && r.inSpike:
		r.router.count(false)
		r.internet.count(false)
		r.endSpike()
	}
	if r.inSpike && server != NotMeasured { // Also if this one got lost.
		r.spikeLen++
		r.router.count(true)
		r.internet.count(true)
	}
}

// newNetwork forgets what was usual on the old one.
func (r *running) newNetwork() {
	r.endSpike()
	r.router, r.internet, r.usual, r.before = nearby{}, nearby{}, nil, 0
}

// otherInternet forgets what was usual for the internet, when another host gets
// its pings.
func (r *running) otherInternet() {
	r.endSpike()
	r.internet = nearby{}
}

func (r *running) addServer(p Ping) (spike, answered bool) {
	if p == NotMeasured {
		r.before = 0
		return false, false
	}
	r.Measured++
	rtt, ok := p.RTT()
	if !ok {
		r.Lost++
		return false, false
	}
	if r.answers == 0 || rtt < r.Lowest {
		r.Lowest = rtt
	}
	r.Highest = max(r.Highest, rtt)
	r.answers++
	r.total += rtt
	r.Average = r.total / time.Duration(r.answers)
	if r.before > 0 {
		r.pairs++
		r.changes += (rtt - r.before).Abs()
		r.Jitter = r.changes / time.Duration(r.pairs)
	}
	r.before = rtt
	if len(r.usual) >= enough {
		spike = rtt > median(slices.Clone(r.usual))+spikeOver
	}
	r.usual = lastOf(append(r.usual, rtt))
	return spike, true
}

// OnSession sets what hears about games that were played, also about one
// that's still going, once a minute. It mustn't block or call the watch.
func (w *Watch) OnSession(fn func(Session)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.session = fn
}

// SetFollow turns noticing games on or off, and saves that.
func (w *Watch) SetFollow(on bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	next := w.saved
	next.NoFollow = !on
	if err := w.save(next); err != nil {
		return err
	}
	if !on {
		w.stopPlaying(Unseen)
		clear(w.running)
	}
	return nil
}

// watchGames looks which game runs until ctx is done.
func (w *Watch) watchGames(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	warned := false
	// Sleep first: a few pings have to be back to know the nearest server.
	for sleep(ctx, lookForGames) {
		w.mu.Lock()
		follow := !w.saved.NoFollow
		w.mu.Unlock()
		if follow {
			games, err := w.games()
			switch {
			case errors.Is(err, errors.ErrUnsupported):
				return
			case err != nil:
				if !warned {
					slog.Warn("can't see which game runs", "err", err)
				}
				warned = true
			default:
				if game := w.saw(ctx, games); game != "" {
					w.addNearest(ctx, game)
				}
				if id := w.wayDue(); id != "" {
					wg.Go(func() { w.checkWayOf(ctx, id) }) // Too long to hold up the next look.
				}
			}
		}
	}
}

// saw takes what a look found. It returns the game that needs a server.
func (w *Watch) saw(ctx context.Context, games []string) (needsServer string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if ctx.Err() != nil || w.saved.NoFollow {
		return ""
	}
	now, p := w.now().Unix(), &w.playing
	w.stopIfLost(now)
	started := w.justStarted(games, now)
	if p.game != "" && !slices.Contains(games, p.game) {
		if p.gone++; p.gone < goneAfter {
			return ""
		}
		w.stopPlaying(Over)
	}
	if len(games) == 0 {
		return ""
	}
	if p.game != "" && started != "" && started != p.game {
		w.stopPlaying(Over) // Two are open. The new one is the one being played.
	}
	if p.game == "" {
		w.startPlaying(cmp.Or(started, games[0]), now)
	}
	// Only while the session has none: someone who picks another one while
	// playing means it.
	if id := w.serverFor(p.game); p.server == "" && id != "" && id != w.saved.Picked &&
		p.pickTries < addTries && now-p.pickedAt >= addAgain {
		p.pickedAt = now
		p.pickTries++
		if err := w.pick(id); err != nil {
			slog.Warn("switch to the server of a game", "err", err)
		}
	}
	p.seen, p.gone = now, 0
	w.useServer(now)
	w.count(now - late)
	if now-p.saved >= saveAgain && now-p.start >= shortest {
		p.saved = now
		w.session(w.sessionNow(Going))
	}
	if w.serverFor(p.game) == "" && !slices.Contains(w.saved.Skip, p.game) && len(w.saved.Servers) < MaxServers &&
		p.tries < addTries && now-p.tried >= addAgain {
		p.tried = now
		p.tries++
		return p.game
	}
	return ""
}

// justStarted returns a game that wasn't there in the looks before, and
// remembers which are there now. mu must be held.
func (w *Watch) justStarted(games []string, now int64) string {
	recent := int64(goneAfter * lookForGames / time.Second)
	var started []string
	for _, g := range games {
		// One missed look isn't a new start.
		if last, ok := w.running[g]; !ok || max(now-last, last-now) > recent {
			started = append(started, g)
		}
		w.running[g] = now
	}
	// If the one being played looks new too, the last look was long ago, like
	// while a server was added.
	if len(started) == 0 || slices.Contains(started, w.playing.game) {
		return ""
	}
	return started[0]
}

// stopIfLost ends the session if nobody looked for a while: the computer
// slept, or someone changed the clock. Every ping calls it before it's written
// down, because that can push out the ones from before. A clock that's
// corrected by a second or two is fine. mu must be held.
func (w *Watch) stopIfLost(now int64) {
	if p := &w.playing; p.game != "" && (now-p.seen > lostSight || now < p.seen-setBack) {
		w.stopPlaying(Unseen)
	}
}

func (w *Watch) startPlaying(game string, now int64) {
	w.linkBefore = w.link // Only changes from now on matter. The clock may have been set back.
	w.playing = playing{game: game, start: now, seen: now, saved: now, counted: now - 1}
}

// stopPlaying ends the session, if there's one. mu must be held.
func (w *Watch) stopPlaying(how OutageState) {
	p := &w.playing
	if p.game != "" && p.seen-p.start >= shortest {
		w.count(p.seen)
		p.sum.endSpike()
		w.session(w.sessionNow(how))
	}
	w.playing = playing{}
}

func (w *Watch) sessionNow(s OutageState) Session {
	p := &w.playing
	return Session{Start: time.Unix(p.start, 0), End: time.Unix(p.seen, 0), State: s, Game: p.game, Server: p.server, Link: w.link, Numbers: p.sum.Numbers, Spikes: p.sum.spikes, Causes: p.sum.causes, Detour: p.detour}
}

// useServer finds out which server the session is about: the picked one, if
// it's one of this game. Numbers of two servers don't mix, so another one
// starts another session.
func (w *Watch) useServer(now int64) {
	p := &w.playing
	i := w.picked()
	if i < 0 || w.places[i].server.Game != p.game || w.places[i].server.ID == p.server {
		return
	}
	if p.server != "" {
		game := p.game
		w.stopPlaying(Over)
		w.startPlaying(game, now)
	}
	p.server = w.places[i].server.ID
}

// count adds the seconds up to one of them. They're a bit late, like the
// minutes, so the last pings are back.
func (w *Watch) count(to int64) {
	p := &w.playing
	i := slices.IndexFunc(w.places, func(pl place) bool { return p.server != "" && pl.server.ID == p.server })
	n := min(to-p.counted, kept)
	if n <= 0 {
		return
	}
	p.counted = to
	if i < 0 {
		return
	}
	pings := func(i int) []Ping { return w.places[i].track.upTo(to, int(n)) }
	atRouter, atInternet := pings(router), pings(internet)
	for s, one := range pings(i) {
		p.sum.add(one, atRouter[s], atInternet[s], w.linkAt(to-n+1+int64(s)))
	}
}

// linkAt is what the computer was connected with in a second not long ago. mu
// must be held.
func (w *Watch) linkAt(second int64) ping.Link {
	if second < w.linkSince {
		return w.linkBefore
	}
	return w.link
}

// serverFor is the server to show for a game: the picked one if it's for this
// game, then the one picked last time, then the nearest in the list. Empty if
// there's none. mu must be held.
func (w *Watch) serverFor(game string) string {
	if i := w.picked(); i >= 0 && w.places[i].server.Game == game {
		return w.saved.Picked
	}
	var best string
	var fastest time.Duration
	for _, pl := range w.places[firstServer:] {
		id := pl.server.ID
		if pl.server.Game != game {
			continue
		}
		if id == w.saved.Last[game] {
			return id
		}
		rtt := Sum(pl.track.upTo(w.now().Unix(), window)).forSorting()
		if best == "" || rtt < fastest {
			best, fastest = id, rtt
		}
	}
	return best
}

// addNearest adds the server of a game that answers fastest.
func (w *Watch) addNearest(ctx context.Context, game string) {
	if err := w.known.Refresh(ctx); err != nil && ctx.Err() == nil {
		slog.Warn("some game server addresses may be old", "err", err)
	}
	list := slices.DeleteFunc(w.known.List(), func(s servers.Server) bool { return s.Game != game || len(s.Addresses) == 0 })
	ctx, cancel := context.WithTimeout(ctx, tryFind+tryWait)
	defer cancel()
	rtts, err := w.Once(ctx, list)
	if err != nil || len(rtts) == 0 {
		return // It's tried again in a minute.
	}
	var id string
	for _, s := range list { // In the order of the list, so a tie always ends the same.
		if rtt, ok := rtts[s.ID]; ok && (id == "" || rtt < rtts[id]) {
			id = s.ID
		}
	}
	server, ok := w.known.Find(id)
	if !ok {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	// A lot can happen in a few seconds.
	if ctx.Err() != nil || w.playing.game != game || w.serverFor(game) != "" || len(w.saved.Servers) >= MaxServers {
		return
	}
	next := w.saved
	next.Servers = append(slices.Clone(next.Servers), id)
	next.Picked = id
	next.remember(game, id)
	if err := w.change(next, func() { w.places = append(w.places, serverPlace(server)) }); err != nil {
		slog.Warn("add the server of a game", "err", err)
		return
	}
	slog.Info("added a game server", "server", id, "game", game)
}

// remember keeps which server was picked for a game.
func (s *settings) remember(game, id string) {
	s.Last = maps.Clone(s.Last) // The old settings stay as they are, in case saving fails.
	if s.Last == nil {
		s.Last = map[string]string{}
	}
	s.Last[game] = id
}
