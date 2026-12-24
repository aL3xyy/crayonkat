package routers

import (
	"cmp"
	"fmt"
	"math"
	"net/netip"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/places"
)

// Hop is one step on the way to a server. One that didn't answer has no address,
// and nothing else either.
type Hop struct {
	Address netip.Addr
	Ping    time.Duration
	Private bool // An address that's only used inside of a network.
	Facts   Facts
}

// Goal is the server at the end of the way.
type Goal struct {
	places.Place
	Ping time.Duration
}

// Level is how sure an estimate is.
type Level string

const (
	Unknown Level = ""
	Low     Level = "Low"    // Weak or contradictory.
	Medium  Level = "Medium" // One good source, and the ping fits.
	High    Level = "High"   // Two sources that don't know from each other.
)

// Guess is where a router most likely is.
type Guess struct {
	City, Country string
	Code          string // Of the country, empty if nobody knows it.
	Spot          places.Spot
	Level         Level
	Near          bool     // Only that it's close to another one there.
	Rough         bool     // It was measured from too far away to be sure about the city.
	Why           []string // The evidence, for people.
}

const (
	// sameCity is how many km apart two sources can put a city.
	sameCity = 100
	// samePing is how much the pings of two neighbours can differ if the cable
	// between them is short. In 2 ms, light gets 200 km far and back.
	samePing = 2 * time.Millisecond
)

// Estimate says where the routers on a way are. here is where the way starts.
// Without it no distance can be checked, and then nothing is said.
//
// A ping never says where something is, only where it can't be: light in a cable
// makes about 100 km there and back in a millisecond. A slow answer proves
// nothing, because routers answer when they have time, and the way back can be
// another one.
func Estimate(here *places.Spot, hops []Hop, goal Goal) []Guess {
	list := make([]Guess, len(hops))
	for i, h := range hops {
		list[i] = h.guess(here)
	}
	if here == nil {
		return list
	}
	checkWay(*here, hops, list)
	// Only what was known before counts, or one guess would lead to the next.
	known := append([]Guess(nil), list...)
	for i, h := range hops {
		if !h.Address.IsValid() || h.Private || known[i].City != "" {
			continue
		}
		for _, n := range []int{i + 1, i - 1} {
			var at Guess
			var ping time.Duration
			what := fmt.Sprintf("at step %d", n+1)
			switch {
			case n < 0:
				continue
			case n < len(hops):
				at, ping = known[n], hops[n].Ping
			case goal.Name != "" && !goal.Region:
				at, ping, what = Guess{City: goal.Name, Code: goal.Code, Spot: goal.Spot, Level: Medium}, goal.Ping, "at the game server"
			}
			if at.Level != Medium && at.Level != High || ping == 0 || (h.Ping-ping).Abs() > samePing || !places.Reaches(*here, at.Spot, h.Ping) {
				continue
			}
			if _, out := h.Facts.Check.rulesOut(at.Spot); out {
				continue
			}
			list[i] = Guess{City: at.City, Country: at.Country, Code: at.Code, Spot: at.Spot, Level: Low, Near: true,
				Why: checked(h, []string{fmt.Sprintf("Its ping is almost the same as %s, which is in %s. It is most likely close to it, but no source confirms that.", what, at.City)})}
			break
		}
	}
	return list
}

// guess is what the sources say about one router, without the others.
func (h Hop) guess(here *places.Spot) Guess {
	switch {
	case !h.Address.IsValid():
		return Guess{Why: []string{"This router did not respond, so its address and location are not known. That is normal, and it still passes your traffic on."}}
	case h.Private:
		return Guess{Why: []string{"It has a private address, which many networks use at the same time. No source can locate it."}}
	case here == nil:
		return Guess{Why: []string{"Set your location first. Without it, CrayonKat can't check whether a city fits your ping."}}
	}
	var found []Guess
	var why []string
	add := func(g Guess, source, evidence string) {
		if r, out := h.Facts.Check.rulesOut(g.Spot); out {
			why = append(why, wrong(source, g.City, r))
			return
		}
		if !places.Reaches(*here, g.Spot, h.Ping) {
			why = append(why, evidence+fmt.Sprintf(" But your ping of %s is too low for %s, so it can't be there.", short(h.Ping), g.City))
			return
		}
		found, why = append(found, g), append(why, evidence)
	}
	at := h.Facts.Located
	if p, ok := places.OfRouter(h.Facts.Name); ok {
		add(Guess{City: p.Name, Code: p.Code, Spot: p.Spot}, "The name of the router", fmt.Sprintf("The name of the router contains the city %s: %s", p.Name, strings.TrimSuffix(h.Facts.Name, "."))+".")
	}
	if at.City != "" {
		evidence := fmt.Sprintf("RIPE NCC, which locates routers around the world, places it in %s.", at.City)
		if at.Nearest > 0 {
			evidence = fmt.Sprintf("RIPE NCC places it in %s. Its fastest reply took %s ms, so the router should be within about %s km of the computer that measured it.", at.City, trim(at.Nearest), Reply{MS: at.Nearest}.around())
		}
		add(Guess{City: at.City, Country: at.Country, Code: at.Code, Spot: at.Spot}, "RIPE NCC", evidence)
	}
	if r, ok := h.Facts.Check.closest(); ok && r.MS <= closeBy && places.Reaches(*here, r.Spot, h.Ping) {
		return h.verified(*here, r, found, why)
	}
	why = checked(h, why)
	switch {
	case len(found) == 0 && len(why) == 0:
		return Guess{Why: []string{"No source knows where this router is."}}
	case len(found) == 0:
		return Guess{Why: why}
	case len(found) == 2 && places.Distance(found[0].Spot, found[1].Spot) > sameCity:
		return Guess{Level: Low, Why: append(why, "The two sources do not agree, so the location stays unknown.")}
	}
	g := found[0]
	g.Level = Medium
	if len(found) == 1 && at.Nearest > closeBy && g.Spot == at.Spot {
		g.Level, g.Rough = Low, true // It can be in the next city as well.
	}
	if len(found) == 2 {
		g.Country = found[1].Country
		if at.Measured {
			g.Level = High
		}
	}
	g.Why = append(why, fmt.Sprintf("Your ping of %s leaves enough time for the distance of about %s km.", short(h.Ping), round(places.Distance(*here, g.Spot))))
	return g
}

// verified is a router that answered a computer close to it. Another source
// that says the same makes it sure.
func (h Hop) verified(here places.Spot, r Reply, found []Guess, why []string) Guess {
	g := Guess{City: r.City, Code: r.Code, Spot: r.Spot, Level: Medium, Why: append([]string{h.Facts.Check.says()}, why...)}
	if name, ok := places.Nearest(r.Spot); ok {
		g.City = name
	}
	for _, f := range found {
		if places.Distance(f.Spot, r.Spot) <= sameCity {
			g.Level = High
			g.Country, g.Code = cmp.Or(g.Country, f.Country), cmp.Or(g.Code, f.Code)
		}
	}
	g.Why = append(g.Why, fmt.Sprintf("Your ping of %s leaves enough time for the distance of about %s km.", short(h.Ping), round(places.Distance(here, g.Spot))))
	return g
}

// checked adds what the pings from other cities say.
func checked(h Hop, why []string) []string {
	if said := h.Facts.Check.says(); said != "" {
		return append(why, said)
	}
	return why
}

// wrong is about a source that a ping proves wrong.
func wrong(source, city string, r Reply) string {
	return fmt.Sprintf("%s says %s. But a computer in %s got a reply in %s ms, so it can't be in %s.", source, city, r.City, trim(r.MS), city)
}

// checkWay looks at the known places in their order. A packet to the second one
// passes the first, and its answer has to come back, so the ping has to be enough
// for all of that. If it isn't, one of them is wrong.
func checkWay(here places.Spot, hops []Hop, list []Guess) {
	from, before := here, ""
	gone := 0.0 // Kilometers until there.
	for i := range list {
		g := &list[i]
		if g.Level != Medium && g.Level != High {
			continue
		}
		far := gone + places.Distance(from, g.Spot)
		if before != "" && far+places.Distance(g.Spot, here) > 200*float64(hops[i].Ping)/float64(time.Millisecond)+2*sameCity {
			g.Level = Low
			g.Why = append(g.Why, fmt.Sprintf("Your ping is too low for the way through %s, so one of the two locations is most likely wrong.", before))
			continue
		}
		gone, from, before = far, g.Spot, g.City
	}
}

func short(d time.Duration) string { return trim(float64(d)/float64(time.Millisecond)) + " ms" }

func trim(ms float64) string {
	if ms < 10 {
		return fmt.Sprintf("%.1f", ms)
	}
	return fmt.Sprintf("%.0f", ms)
}

func round(km float64) string { return fmt.Sprintf("%.0f", max(math.Round(km/100)*100, 100)) }
