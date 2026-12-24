package connection

// Cause is where the problem looks to be. It's a good guess, not proof.
type Cause int

const (
	Unsure         Cause = iota // Not enough measured yet.
	Fine                        // Nothing's wrong.
	NoConnection                // This machine has no network.
	Home                        // WiFi, cable or router.
	HomeOrProvider              // The router can't be measured, so it's one of the two.
	Provider                    // Or another device using up the line.
	GameServer                  // Or the way to it.
	LineBusy                    // This computer fills the line itself, with a big download.
)

func (c Cause) String() string {
	return [...]string{"unsure", "fine", "no connection", "home", "home or provider", "provider", "game server", "busy"}[c]
}

// Verdict is the headline: where the problem is, and how bad.
type Verdict struct {
	Cause Cause
	State State
}

// blame compares the three. Packets pass them in this order, so a problem
// shows up in everything behind it. A place only gets the blame if everything
// behind it has trouble too: routers and big hosts answer pings when they have
// time, so one that's slow by itself doesn't slow anything else down.
func blame(router, internet, game State) Verdict {
	trouble := func(s State) bool { return s == Unstable || s == Bad }
	switch {
	case internet == Offline:
		return Verdict{NoConnection, Offline}
	case internet == Measuring || internet == None:
		return Verdict{Unsure, Measuring}
	}
	// The furthest place that can be measured shows what a game notices.
	end := internet
	if game == Good || trouble(game) {
		end = game
	}
	switch {
	case !trouble(end):
		return Verdict{Fine, Good}
	case !trouble(internet):
		return Verdict{GameServer, end}
	case trouble(router):
		return Verdict{Home, end}
	case router == Good:
		return Verdict{Provider, end}
	}
	return Verdict{HomeOrProvider, end}
}

// steadyFor is how many seconds a headline has to be out of date before it
// changes. Without it, it would flicker.
const steadyFor = 5

// steady holds the headline still.
type steady struct {
	shown Verdict
	wrong int // Seconds in a row that said something else.
}

// next takes the verdict of this second and returns the one to show.
func (s *steady) next(v Verdict) Verdict {
	if v == s.shown {
		s.wrong = 0
		return s.shown
	}
	s.wrong++
	// Nothing to hold on to at the start and after sleep.
	if s.wrong >= steadyFor || s.shown.Cause == Unsure || v.Cause == Unsure {
		s.shown, s.wrong = v, 0
	}
	return s.shown
}
