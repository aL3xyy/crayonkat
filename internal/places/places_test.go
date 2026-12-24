package places

import (
	"math"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/servers"
)

var nan = math.NaN()

// A server without a place would be missing on the map without a word.
func TestEveryServerHasAPlace(t *testing.T) {
	catalog := servers.New("")
	for _, s := range catalog.List() {
		if _, ok := OfCity(s.City); !ok {
			t.Errorf("%s: no place for %q", s.ID, s.City)
		}
	}
}

func TestOfCity(t *testing.T) {
	for _, tc := range []struct {
		city, name string
		region     bool
	}{
		{"Mumbai", "Mumbai", false},
		{"Shanghai (Telecom)", "Shanghai", false}, // Three providers, one city.
		{"Europe", "Europe", true}, {"NA West", "NA West", true}, {"Ohio", "Ohio", true},
	} {
		if p, ok := OfCity(tc.city); !ok || p.Name != tc.name || p.Region != tc.region {
			t.Errorf("%s: %+v, %v", tc.city, p, ok)
		}
	}
	if p, ok := OfCity("Atlantis"); ok {
		t.Errorf("Atlantis is at %+v", p)
	}
}

func TestOfRouter(t *testing.T) {
	for _, tc := range []struct{ host, want string }{
		{"1234.sgw.equinix.com", "Singapore"},
		{"1234.sgw.equinix.com.", "Singapore"}, // DNS ends names with a dot.
		{"be2813.ccr41.fra03.atlas.cogentco.com", "Frankfurt"},
		{"100ge1-1.core1.sin1.he.net", "Singapore"},
		{"ae1.cr1-lon1.ip4.gtt.net", "London"},
		{"ae1.cs1.fra6.de.eth.zayo.com", "Frankfurt"},
		{"ae-1-3501.edge4.Frankfurt1.Level3.net", "Frankfurt"},
		{"if-ae-2-2.tcore1.mlv-mumbai.as6453.net", "Mumbai"},
		{"if-ae-5-2.tcore2.svw-singapore.as6453.net", "Singapore"},
		{"ffm-bb2-link.ip.twelve99.net", "Frankfurt"},
		{"snge-b1-link.ip.twelve99.net", "Singapore"},
		{"ae-1.r20.sngpsi07.sg.bb.gin.ntt.net", "Singapore"},

		// Seen on real routes in December 2026.
		{"ae-72.a02.sngpsi07.sg.bb.gin.ntt.net", "Singapore"},
		{"ae0.cr4-dal7.ip4.gtt.net", "Dallas"},
		{"be3496.ccr42.jfk02.atlas.cogentco.com", "New York"},
		{"be1.core1.sjc2.he.net", "San Jose"},
		{"5-2-2.ear3.london2.level3.net", "London"},
		{"if-bundle-32-2.qcore1.lvw-losangeles.as6453.net", "Los Angeles"},
		{"i-93.sgpl-core03.telstraglobal.net", "Singapore"},
		{"port-channel80.core1.fmt1.he.net", ""}, // Fremont, which isn't in the list.

		// Nothing to go by. A wrong city is worse than none.
		{"", ""}, {"dsl-1-2-3-4.example.com", ""},
		{"xyz1.he.net", ""},                     // Not a code we know.
		{"sin1.he.net.example.com", ""},         // Somebody else's name.
		{"fake-he.net", ""},                     //
		{"i113.0.203.example.net.om", ""},       // A company in Oman can have routers anywhere.
		{"customer-fra.edge.cogentco.com", ""},  // Not where Cogent puts the city.
		{"singapore.example.net", ""},           // Not a network we know.
		{"as6453.net", ""}, {".as6453.net", ""}, //
	} {
		p, ok := OfRouter(tc.host)
		if ok != (tc.want != "") || p.Name != tc.want {
			t.Errorf("%q: %q, %v, want %q", tc.host, p.Name, ok, tc.want)
		}
	}
}

func TestReaches(t *testing.T) {
	delhi, _ := OfCity("Mumbai")
	singapore, _ := OfRouter("1234.sgw.equinix.com")
	// About 3,900 km, so at least 39 ms there and back.
	for ping, want := range map[time.Duration]bool{12 * time.Millisecond: false, 30 * time.Millisecond: false, 45 * time.Millisecond: true, 300 * time.Millisecond: true} {
		if got := Reaches(delhi.Spot, singapore.Spot, ping); got != want {
			t.Errorf("in %v: %v", ping, got)
		}
	}
	// Someone clicks on a map, so their own place is a bit off.
	if !Reaches(delhi.Spot, Spot{delhi.Lat + .5, delhi.Lon}, time.Millisecond) {
		t.Error("50 km in 1 ms are possible")
	}
	// The short way around the globe.
	if km := Distance(Spot{0, 179}, Spot{0, -179}); km < 200 || km > 250 {
		t.Errorf("across the date line: %.0f km", km)
	}
}

func TestSpotValid(t *testing.T) {
	for s, want := range map[Spot]bool{{8.5, 77}: true, {-90, 180}: true, {91, 0}: false, {0, 181}: false, {nan, 0}: false} {
		if got := s.Valid(); got != want {
			t.Errorf("%v: %v", s, got)
		}
	}
}

// Every city has a flag. Only areas over several countries have none.
func TestCountries(t *testing.T) {
	for city := range cities {
		if p, _ := OfCity(city); len(p.Code) != 2 {
			t.Errorf("no country for %s", city)
		}
	}
	for name := range countries {
		if _, ok := OfCity(name); !ok {
			t.Errorf("%s has a country and isn't in the list", name)
		}
	}
}
