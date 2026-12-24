// Package places knows where cities are, and which city a router is in when its
// name says so. It asks nobody: all of it is in the program.
package places

import (
	"math"
	"regexp"
	"strings"
	"time"
)

// Spot is a point on the globe, in degrees.
type Spot struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Valid says if there's such a point.
func (s Spot) Valid() bool { // NaN is neither, so not the other way around.
	return s.Lat >= -90 && s.Lat <= 90 && s.Lon >= -180 && s.Lon <= 180
}

// Place is a city, or a bigger area around its Spot.
type Place struct {
	Name string
	Spot
	Region bool   // Somewhere around there, like "Europe".
	Code   string // Of the country, like "SG". Empty for an area over several.
}

// cities are the ones with game servers, and the ones where the big networks
// meet.
var cities = map[string]Spot{
	"Amsterdam": {52.35, 4.92}, "Ashburn": {39.04, -77.49}, "Athens": {37.98, 23.73}, "Atlanta": {33.75, -84.39}, "Auckland": {-36.85, 174.76},
	"Bangkok": {13.75, 100.52}, "Beijing": {39.93, 116.39}, "Brussels": {50.85, 4.35}, "Bucharest": {44.43, 26.1}, "Budapest": {47.5, 19.08},
	"Buenos Aires": {-34.6, -58.4}, "Cape Town": {-33.92, 18.43}, "Chengdu": {30.67, 104.07}, "Chennai": {13.09, 80.28}, "Chicago": {41.83, -87.75},
	"Copenhagen": {55.68, 12.56}, "Dallas": {32.82, -96.84}, "Denver": {39.74, -104.98}, "Dubai": {25.23, 55.28}, "Dublin": {53.33, -6.25},
	"Frankfurt": {50.1, 8.68}, "Fujairah": {25.12, 56.34}, "Guangzhou": {23.15, 113.33}, "Hamburg": {53.55, 10}, "Helsinki": {60.18, 24.93},
	"Hong Kong": {22.31, 114.18}, "Houston": {29.82, -95.34}, "Istanbul": {41.1, 29.01}, "Jakarta": {-6.17, 106.83}, "Johannesburg": {-26.17, 28.03},
	"Kuala Lumpur": {3.17, 101.7}, "Lima": {-12.05, -77.05}, "Lisbon": {38.72, -9.14}, "London": {51.5, -0.12}, "Los Angeles": {33.99, -118.18},
	"Madrid": {40.4, -3.68}, "Manila": {14.6, 120.98}, "Marseille": {43.29, 5.38}, "Melbourne": {-37.82, 144.97}, "Miami": {25.79, -80.22},
	"Milan": {45.47, 9.2}, "Mumbai": {19.02, 72.86}, "New Delhi": {28.6, 77.2}, "New York": {40.75, -73.98}, "Osaka": {34.75, 135.46},
	"Oslo": {59.92, 10.75}, "Palo Alto": {37.44, -122.14}, "Paris": {48.87, 2.33}, "Prague": {50.08, 14.47}, "San Jose": {37.3, -121.85},
	"Santiago": {-33.45, -70.67}, "São Paulo": {-23.56, -46.63}, "Seattle": {47.57, -122.34}, "Seoul": {37.57, 127}, "Shanghai": {31.22, 121.44},
	"Singapore": {1.29, 103.86}, "Sofia": {42.69, 23.31}, "Stockholm": {59.35, 18.1}, "Sydney": {-33.92, 151.19}, "Taipei": {25.04, 121.57},
	"Tel Aviv": {32.08, 34.77}, "Tokyo": {35.69, 139.75}, "Toronto": {43.7, -79.42}, "Vienna": {48.2, 16.37}, "Warsaw": {52.25, 21},
	"Washington": {38.9, -77.01}, "Zurich": {47.38, 8.55},
}

// regions are what the server list calls places that aren't one city. The spot
// is only where the name goes on a map.
var regions = map[string]Spot{
	"Asia": {25, 100}, "Brazil": {-14, -52}, "Europe": {49, 12}, "Guam": {13.45, 144.78}, "Mexico": {23, -102}, "N. California": {38.5, -121.5},
	"NA Central": {40, -96}, "NA East": {39, -78}, "NA West": {40, -119}, "Oceania": {-27, 140}, "Ohio": {40.3, -82.8}, "Oregon": {44, -120.5},
	"Texas": {31.5, -99}, "UAE": {24.2, 54.4}, "Virginia": {37.8, -78.2},
}

// countries are the codes of the countries (ISO 3166).
var countries = func() map[string]string {
	m := map[string]string{}
	for code, names := range map[string]string{
		"AE": "Dubai,Fujairah,UAE",
		"AR": "Buenos Aires",
		"AT": "Vienna",
		"AU": "Melbourne,Sydney",
		"BE": "Brussels",
		"BG": "Sofia",
		"BR": "São Paulo,Brazil",
		"CA": "Toronto",
		"CH": "Zurich",
		"CL": "Santiago",
		"CN": "Beijing,Chengdu,Guangzhou,Shanghai",
		"CZ": "Prague",
		"DE": "Frankfurt,Hamburg",
		"DK": "Copenhagen",
		"ES": "Madrid",
		"EU": "Europe",
		"FI": "Helsinki",
		"FR": "Marseille,Paris",
		"GB": "London",
		"GR": "Athens",
		"GU": "Guam",
		"HK": "Hong Kong",
		"HU": "Budapest",
		"ID": "Jakarta",
		"IE": "Dublin",
		"IL": "Tel Aviv",
		"IN": "Chennai,Mumbai,New Delhi",
		"IT": "Milan",
		"JP": "Osaka,Tokyo",
		"KR": "Seoul",
		"MX": "Mexico",
		"MY": "Kuala Lumpur",
		"NL": "Amsterdam",
		"NO": "Oslo",
		"NZ": "Auckland",
		"PE": "Lima",
		"PH": "Manila",
		"PL": "Warsaw",
		"PT": "Lisbon",
		"RO": "Bucharest",
		"SE": "Stockholm",
		"SG": "Singapore",
		"TH": "Bangkok",
		"TR": "Istanbul",
		"TW": "Taipei",
		"US": "Ashburn,Atlanta,Chicago,Dallas,Denver,Houston,Los Angeles,Miami,New York,Palo Alto,San Jose,Seattle,Washington,N. California,Ohio,Oregon,Texas,Virginia",
		"ZA": "Cape Town,Johannesburg",
	} {
		for _, name := range strings.Split(names, ",") {
			m[name] = code
		}
	}
	return m
}()

// OfCity is the place of a name in the server list.
func OfCity(name string) (Place, bool) {
	name, _, _ = strings.Cut(name, " (") // "Beijing (Unicom)" is about the provider.
	if s, ok := cities[name]; ok {
		return Place{Name: name, Spot: s, Code: countries[name]}, true
	}
	s, ok := regions[name]
	return Place{Name: name, Spot: s, Region: true, Code: countries[name]}, ok
}

// network is a company that puts the city in the names of its routers, always
// in the same part. Without knowing the company it would be a guess: anybody
// can call a computer "london".
type network struct {
	name *regexp.Regexp // The first group is the code of the city.
	city map[string]string
}

var networks = []network{
	{regexp.MustCompile(`^[a-z0-9-]+\.([a-z]{3})\.equinix\.com$`), map[string]string{"sgw": "Singapore"}},
	{regexp.MustCompile(`\.([a-z]{3})\d\d\.atlas\.cogentco\.com$`), airports},
	{regexp.MustCompile(`\.([a-z]{3})\d+\.he\.net$`), airports},
	{regexp.MustCompile(`\.cr\d+-([a-z]{3})\d+\.ip4\.gtt\.net$`), airports},
	{regexp.MustCompile(`\.([a-z]{3})\d+\.[a-z]{2}\.(?:eth\.)?zayo\.com$`), airports},
	{regexp.MustCompile(`\.([a-z]{3})\d+\.pccwbtn\.net$`), airports},
	{regexp.MustCompile(`\.([a-z]+)\d+\.level3\.net$`), spelled},
	{regexp.MustCompile(`\.[a-z0-9]+-([a-z]+)\.as6453\.net$`), spelled}, // Tata.
	{regexp.MustCompile(`\.([a-z]{4})-core\d+\.telstraglobal\.net$`), map[string]string{"sgpl": "Singapore"}},
	{regexp.MustCompile(`^([a-z]+)-bb?\d+-link\.ip\.twelve99\.net$`), map[string]string{ // Arelion.
		"adm": "Amsterdam", "ash": "Ashburn", "atl": "Atlanta", "chi": "Chicago", "dls": "Dallas", "ffm": "Frankfurt", "hbg": "Hamburg",
		"hls": "Helsinki", "hnk": "Hong Kong", "ldn": "London", "mad": "Madrid", "mei": "Marseille", "nyk": "New York", "prs": "Paris",
		"sjo": "San Jose", "snge": "Singapore", "tky": "Tokyo", "win": "Vienna",
	}},
	{regexp.MustCompile(`\.[ar]\d+\.([a-z]{6})\d\d\.[a-z]{2}\.[a-z]{2}\.gin\.ntt\.net$`), map[string]string{
		"amstnl": "Amsterdam", "asbnva": "Ashburn", "chcgil": "Chicago", "dllstx": "Dallas", "frnkge": "Frankfurt", "londen": "London",
		"lsanca": "Los Angeles", "mdrdsp": "Madrid", "miamfl": "Miami", "osakjp": "Osaka", "parsfr": "Paris", "snjsca": "San Jose",
		"sngpsi": "Singapore", "sttlwa": "Seattle", "sydnau": "Sydney", "tokyjp": "Tokyo",
	}},
}

// airports are the codes most networks use for their cities.
var airports = map[string]string{
	"akl": "Auckland", "ams": "Amsterdam", "arn": "Stockholm", "ash": "Ashburn", "ath": "Athens", "atl": "Atlanta", "bkk": "Bangkok",
	"bom": "Mumbai", "bru": "Brussels", "bud": "Budapest", "cdg": "Paris", "cgk": "Jakarta", "cph": "Copenhagen", "dal": "Dallas", "dca": "Washington",
	"del": "New Delhi", "den": "Denver", "dfw": "Dallas", "dub": "Dublin", "dxb": "Dubai", "eze": "Buenos Aires", "fra": "Frankfurt",
	"gru": "São Paulo", "ham": "Hamburg", "hel": "Helsinki", "hkg": "Hong Kong", "iad": "Ashburn", "iah": "Houston", "icn": "Seoul",
	"ist": "Istanbul", "jfk": "New York", "jnb": "Johannesburg", "kul": "Kuala Lumpur", "lax": "Los Angeles", "lhr": "London", "lim": "Lima",
	"lis": "Lisbon", "lon": "London", "maa": "Chennai", "mad": "Madrid", "mel": "Melbourne", "mia": "Miami", "mil": "Milan", "mnl": "Manila",
	"mrs": "Marseille", "mxp": "Milan", "nrt": "Tokyo", "nyc": "New York", "ord": "Chicago", "osa": "Osaka", "osl": "Oslo", "otp": "Bucharest",
	"pao": "Palo Alto", "par": "Paris", "prg": "Prague", "scl": "Santiago", "sea": "Seattle", "sin": "Singapore", "sjc": "San Jose",
	"sof": "Sofia", "sto": "Stockholm", "syd": "Sydney", "tpe": "Taipei", "tyo": "Tokyo", "vie": "Vienna", "waw": "Warsaw", "yyz": "Toronto",
	"zrh": "Zurich",
}

// spelled are the cities by their name in small letters without spaces.
var spelled = func() map[string]string {
	m := map[string]string{"newyork": "New York", "saopaulo": "São Paulo"}
	for name := range cities {
		m[strings.ToLower(strings.ReplaceAll(name, " ", ""))] = name
	}
	return m
}()

// OfRouter is the city in the DNS name of a router, false if it has none that's
// sure enough.
func OfRouter(host string) (Place, bool) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, n := range networks {
		if m := n.name.FindStringSubmatch(host); m != nil {
			city, ok := n.city[m[1]]
			return Place{Name: city, Spot: cities[city], Code: countries[city]}, ok
		}
	}
	return Place{}, false
}

// Nearest is the closest city it knows, if there's one within 100 km.
func Nearest(at Spot) (name string, ok bool) {
	best := 100.0
	for city, s := range cities {
		if d := Distance(at, s); d < best {
			name, best = city, d
		}
	}
	return name, name != ""
}

const (
	earth = 6371 // Kilometers from the middle to the ground.
	// perMs is how far away something can be for each millisecond of ping.
	// Light in a cable makes about 200 km in one, and it has to come back.
	perMs = 100
	// off is how far a click on the map may be beside the real place.
	off = 100
)

// Distance is in kilometers, the short way around the globe.
func Distance(a, b Spot) float64 {
	rad := func(deg float64) float64 { return deg * math.Pi / 180 }
	sinLat, sinLon := math.Sin(rad(b.Lat-a.Lat)/2), math.Sin(rad(b.Lon-a.Lon)/2)
	h := sinLat*sinLat + math.Cos(rad(a.Lat))*math.Cos(rad(b.Lat))*sinLon*sinLon
	return 2 * earth * math.Asin(math.Sqrt(min(h, 1)))
}

// Reaches says if an answer from b can be at a that fast. If not, one of the
// two isn't where it seems to be.
func Reaches(a, b Spot, ping time.Duration) bool {
	return Distance(a, b) <= off+perMs*float64(ping)/float64(time.Millisecond)
}
