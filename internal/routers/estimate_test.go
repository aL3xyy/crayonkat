package routers

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/places"
)

var (
	colombo   = places.Spot{Lat: 6.93, Lon: 79.85}
	chennai   = Located{City: "Chennai", Country: "India", Spot: places.Spot{Lat: 13.09, Lon: 80.28}, Measured: true, Nearest: 2.4}
	singapore = Located{City: "Singapore", Country: "Singapore", Spot: places.Spot{Lat: 1.29, Lon: 103.85}, Measured: true}
	frankfurt = Located{City: "Frankfurt am Main", Country: "Germany", Spot: places.Spot{Lat: 50.12, Lon: 8.68}, Measured: true}
)

const equinix = "1234.sgw.equinix.com"

func hop(ping int, name string, at Located) Hop {
	return Hop{Address: netip.MustParseAddr("203.0.113.1"), Ping: time.Duration(ping) * time.Millisecond, Facts: Facts{Name: name, Located: at}}
}

func TestEstimate(t *testing.T) {
	copied := singapore
	copied.Measured = false // RIPE only read the name too.
	none := Located{}
	dubai, _ := places.OfCity("Dubai")
	from := func(city string, ms float64) Reply {
		p, _ := places.OfCity(city)
		return Reply{City: city, Spot: p.Spot, MS: ms}
	}
	pinged := func(h Hop, list ...Reply) Hop {
		h.Facts.Check = Check{Done: true, Replies: list}
		return h
	}
	inSingapore := singapore
	inSingapore.Measured = false
	slow := Located{City: "Dubai", Spot: dubai.Spot, Measured: true, Nearest: 7.8}
	for _, tc := range []struct {
		name  string
		hops  []Hop
		i     int
		city  string
		level Level
		near  bool
		why   string
	}{
		{"two sources agree", []Hop{hop(60, equinix, singapore)}, 0, "Singapore", High, false, "name of the router"},
		{"the same source twice", []Hop{hop(60, equinix, copied)}, 0, "Singapore", Medium, false, "name of the router"},
		{"only the name", []Hop{hop(60, equinix, none)}, 0, "Singapore", Medium, false, "60 ms"},
		{"only measured", []Hop{hop(27, "", chennai)}, 0, "Chennai", Medium, false, "Its fastest reply took 2.4 ms, so the router should be within about 240 km"},
		{"too fast to be there", []Hop{hop(27, "", frankfurt)}, 0, "", Unknown, false, "too low for Frankfurt am Main"},
		{"one of two is too fast", []Hop{hop(40, equinix, frankfurt)}, 0, "Singapore", Medium, false, "too low for Frankfurt am Main"},
		{"two sources disagree", []Hop{hop(300, equinix, frankfurt)}, 0, "", Low, false, "do not agree"},
		{"nothing known", []Hop{hop(60, "", none)}, 0, "", Unknown, false, "No source"},
		{"next to a known one, same ping", []Hop{hop(27, "", chennai), hop(59, "", none), hop(60, equinix, singapore)}, 1, "Singapore", Low, true, "almost the same as at step 3"},
		{"next to a known one, other ping", []Hop{hop(27, "", chennai), hop(45, "", none), hop(60, equinix, singapore)}, 1, "", Unknown, false, "No source"},
		{"a silent one in between", []Hop{hop(59, "", none), {}, hop(60, equinix, singapore)}, 0, "", Unknown, false, "No source"},
		{"a guess is no reason for the next guess", []Hop{hop(60, equinix, singapore), hop(61, "", none), hop(62, "", none)}, 2, "", Unknown, false, "No source"},
		{"next to the server", []Hop{hop(139, "", none)}, 0, "Dubai", Low, true, "game server"},
		{"RIPE and a ping agree", []Hop{pinged(hop(58, "", inSingapore), from("Singapore", 1.5), from("New Delhi", 77))}, 0, "Singapore", High, false, "from Singapore in 1.5 ms, so it is within about 150 km"},
		{"only pinged", []Hop{pinged(hop(58, "", none), from("Singapore", 1.5))}, 0, "Singapore", Medium, false, "150 km"},
		{"the ping proves RIPE wrong", []Hop{pinged(hop(58, "", chennai), from("Singapore", 1.5))}, 0, "Singapore", Medium, false, "can't be in Chennai"},
		{"the ping proves the name wrong", []Hop{pinged(hop(58, equinix, none), from("Chennai", 1))}, 0, "Chennai", Medium, false, "can't be in Singapore"},
		{"pinged from too far away to say", []Hop{pinged(hop(135, "", none), from("Dubai", 6))}, 0, "", Unknown, false, "within about 600 km"},
		{"pinged from the other end of the world", []Hop{pinged(hop(58, "", none), from("Frankfurt", 150))}, 0, "", Unknown, false, "a slow one does not show where a router is"},
		{"two replies that can't both be true", []Hop{pinged(hop(200, "", none), from("Singapore", 1), from("Frankfurt", 1))}, 0, "", Unknown, false, "contradict"},
		{"it ignores them", []Hop{pinged(hop(27, "", chennai), from("Chennai", 0))}, 0, "Chennai", Medium, false, "did not respond to pings from other cities"},
		{"RIPE was too far away to be sure", []Hop{hop(100, "", slow)}, 0, "Dubai", Low, false, "7.8 ms"},
		{"silent", []Hop{{}}, 0, "", Unknown, false, "did not respond"},
		{"a private address", []Hop{{Address: netip.MustParseAddr("10.0.0.1"), Private: true, Ping: 139 * time.Millisecond}}, 0, "", Unknown, false, "private"},
		// Colombo, Frankfurt, Singapore and back is 28,000 km, which takes 140 ms.
		{"no time for that way", []Hop{hop(95, "", frankfurt), hop(100, equinix, singapore)}, 1, "Singapore", Low, false, "too low for the way"},
	} {
		got := Estimate(&colombo, tc.hops, Goal{dubai, 140 * time.Millisecond})[tc.i]
		if got.City != tc.city || got.Level != tc.level || got.Near != tc.near || !strings.Contains(strings.Join(got.Why, " "), tc.why) {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
	// Nobody can check the distance without a place.
	if got := Estimate(nil, []Hop{hop(60, equinix, singapore)}, Goal{})[0]; got.City != "" || got.Level != Unknown || len(got.Why) == 0 {
		t.Errorf("without a place: %+v", got)
	}
}
