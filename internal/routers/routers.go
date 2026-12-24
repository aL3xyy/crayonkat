// Package routers finds out about the routers on the way to a server: their name,
// who runs them and where they are. It asks others only if someone wants to know,
// and keeps the answers, because a router rarely moves.
package routers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/files"
	"github.com/aL3xyy/crayonkat/internal/places"
	"github.com/aL3xyy/crayonkat/internal/provider"
)

const (
	// ripe is the IPmap service of RIPE NCC, open for public use. It takes many
	// addresses at once, so a whole way is one question.
	ripe = "https://ipmap-api.ripe.net/v1/locate/all"
	// keep is how long an answer is good for, and most how many are kept.
	keep = 30 * 24 * time.Hour
	most = 2000
	// askAgain is how long after a failure whoever looks at a route has it asked
	// again. Globalping counts its pings by the hour.
	askAgain = time.Hour
	// giveUp is how long the names, RIPE NCC and the owners may take together.
	// Nobody waits for it.
	giveUp = 8 * time.Second
)

// Facts are what others know about a router. Any of it can be missing.
type Facts struct {
	Name     string         `json:"name,omitempty"` // In DNS.
	Owner    provider.Owner `json:"owner,omitzero"`
	Located  Located        `json:"located,omitzero"`
	Check    Check          `json:"check,omitzero"`
	Checking bool           `json:"-"` // The pings from other cities are on their way.
}

// Located is where RIPE NCC says a router is.
type Located struct {
	City    string `json:"city"`
	Country string `json:"country,omitempty"`
	Code    string `json:"code,omitempty"` // Of the country, like "SG".
	places.Spot
	Measured bool    `json:"measured,omitempty"` // Not only read from the name.
	Nearest  float64 `json:"nearest,omitempty"`  // The ping in ms from the closest place it was measured from.
}

type entry struct {
	Facts
	At    time.Time `json:"at"`
	Again bool      `json:"again,omitempty"` // Something failed, so ask again next time.
}

// Book knows the routers someone asked about.
type Book struct {
	ctx  context.Context // Ends when the program does.
	path string

	nameOf func(context.Context, netip.Addr) string // Empty if it has none.
	owners func(context.Context, []netip.Addr) (map[netip.Addr]provider.Owner, error)
	locate func(context.Context, []netip.Addr) (map[netip.Addr]Located, error)

	check func(ctx context.Context, addr netip.Addr, cities []string) ([]Reply, error)

	mu     sync.Mutex
	known  map[netip.Addr]entry
	asking map[netip.Addr]bool
}

// New returns a Book with the answers saved at path. An empty path keeps them in
// memory only.
func New(ctx context.Context, path string) *Book {
	b := &Book{ctx: ctx, path: path, nameOf: nameOf, owners: provider.Owners, known: map[netip.Addr]entry{}, asking: map[netip.Addr]bool{}}
	b.locate = func(ctx context.Context, list []netip.Addr) (map[netip.Addr]Located, error) {
		return locate(ctx, ripe, list)
	}
	b.check = func(ctx context.Context, a netip.Addr, cities []string) ([]Reply, error) {
		return check(ctx, globalping, askEvery, a, cities)
	}
	if path == "" {
		return b
	}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &b.known)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("saved routers unreadable, asking again", "file", path, "err", err)
	}
	if err != nil || b.known == nil {
		b.known = map[netip.Addr]entry{}
	}
	return b
}

// Get returns what's known about a router. It's false if nobody asked yet or
// it's time to ask again, and true while the answers are on their way.
func (b *Book) Get(addr netip.Addr) (Facts, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.known[addr]
	e.Checking = b.asking[addr]
	age := time.Since(e.At).Abs()
	return e.Facts, b.asking[addr] || ok && age < keep && !(e.Again && age >= askAgain)
}

// Look finds out about routers with a public address. It returns right away, and
// Get has the answers a moment later. They're pinged from the cities the whole
// way goes through, and from goal, the city at its end.
func (b *Book) Look(addrs, way []netip.Addr, goal string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var list []netip.Addr
	for _, a := range addrs {
		e, ok := b.known[a]
		if !a.IsValid() || b.asking[a] || ok && !e.Again && time.Since(e.At).Abs() < keep {
			continue
		}
		b.asking[a] = true
		list = append(list, a)
	}
	if len(list) > 0 {
		go b.load(list, slices.Concat(list, way), goal)
	}
}

// load asks about the ones in list. The others on the way only help to choose the
// cities to ping from.
func (b *Book) load(list, way []netip.Addr, goal string) {
	// Something else can have failed. The pings that worked aren't sent again.
	done := map[netip.Addr]bool{}
	b.mu.Lock()
	for _, a := range list {
		c := b.known[a].Check
		done[a] = c.Done && time.Since(c.At).Abs() < keep-time.Hour // They end a bit later than the rest.
	}
	b.mu.Unlock()
	b.find(list)
	b.ping(list, done, b.cities(way, goal))
}

// find asks for what others know already.
func (b *Book) find(list []netip.Addr) {
	ctx, cancel := context.WithTimeout(b.ctx, giveUp)
	defer cancel()
	var names map[netip.Addr]string
	var owners map[netip.Addr]provider.Owner
	var located map[netip.Addr]Located
	var errNames, errOwners, errLocated error
	var wg sync.WaitGroup
	wg.Go(func() { names, errNames = b.names(ctx, list) })
	wg.Go(func() { owners, errOwners = b.owners(ctx, list) })
	wg.Go(func() { located, errLocated = b.locate(ctx, list) })
	wg.Wait()
	err := errors.Join(errNames, errOwners, errLocated)
	if err != nil && b.ctx.Err() == nil {
		slog.Warn("look up the routers on the way", "err", err)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	for _, a := range list {
		was := b.known[a].Facts // Better than nothing, if a source is down.
		owner := owners[a]
		if owner.Name == "" { // Its name is a question of its own, and can fail alone.
			owner = cmp.Or(was.Owner, owner)
		}
		f := Facts{Name: cmp.Or(names[a], was.Name), Owner: owner, Located: cmp.Or(located[a], was.Located), Check: was.Check}
		// Only for what's missing. A name that didn't come counts as none: some
		// name servers never answer.
		again := errLocated != nil && f.Located.City == "" || errOwners != nil && f.Owner.Name == ""
		b.known[a] = entry{f, now, again}
	}
	if err := b.save(); err != nil {
		slog.Warn("save the routers", "err", err)
	}
}

// ping checks where the routers are, from the cities the others named: the
// closer a computer is to a router, the faster it gets an answer.
func (b *Book) ping(list []netip.Addr, done map[netip.Addr]bool, cities []string) {
	ctx, cancel := context.WithTimeout(b.ctx, checkFor)
	defer cancel()
	var wg sync.WaitGroup
	started := 0
	for _, a := range list {
		if done[a] || started >= atOnce || len(cities) == 0 {
			b.pinged(a, nil, nil)
			continue
		}
		started++
		wg.Go(func() {
			replies, err := b.check(ctx, a, cities)
			b.pinged(a, replies, err)
		})
	}
	wg.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.save(); err != nil {
		slog.Warn("save the routers", "err", err)
	}
}

func (b *Book) pinged(a netip.Addr, replies []Reply, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.asking, a)
	e := b.known[a]
	switch {
	case err != nil:
		e.Again = true
		if b.ctx.Err() == nil {
			slog.Warn("ping a router from other cities", "err", err)
		}
	case len(replies) > 0:
		e.Check = Check{Done: true, At: time.Now(), Replies: replies}
	}
	b.known[a] = e
}

// cities are the ones a router of this way can be in, as far as anybody knows.
// The one of the server is always there.
func (b *Book) cities(way []netip.Addr, goal string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var cities []string
	add := func(city string) {
		if city != "" && !slices.Contains(cities, city) {
			cities = append(cities, city)
		}
	}
	for _, a := range way {
		f := b.known[a].Facts
		// A part of a city has no computers of its own.
		if name, ok := places.Nearest(f.Located.Spot); ok && f.Located.City != "" {
			add(name)
		} else {
			add(f.Located.City)
		}
		p, _ := places.OfRouter(f.Name)
		add(p.Name)
	}
	p, ok := places.OfCity(goal)
	if !ok || p.Region {
		return cities[:min(len(cities), fromCities)]
	}
	cities = slices.DeleteFunc(cities, func(c string) bool { return c == p.Name })
	return append(cities[:min(len(cities), fromCities-1)], p.Name)
}

// save writes the newest ones. Needs b.mu.
func (b *Book) save() error {
	if len(b.known) > most {
		old := slices.SortedFunc(maps.Keys(b.known), func(x, y netip.Addr) int { return b.known[x].At.Compare(b.known[y].At) })
		for _, a := range old[:len(old)-most] {
			delete(b.known, a)
		}
	}
	if b.path == "" {
		return nil
	}
	data, err := json.Marshal(b.known)
	if err != nil {
		return err
	}
	return files.Replace(b.path, data)
}

// names asks for all of them at once. Windows does that in one piece and can't
// be interrupted, so it isn't waited for longer than ctx.
func (b *Book) names(ctx context.Context, list []netip.Addr) (map[netip.Addr]string, error) {
	type found struct {
		addr netip.Addr
		name string
	}
	answers := make(chan found, len(list))
	for _, a := range list {
		go func() { answers <- found{a, b.nameOf(ctx, a)} }()
	}
	names := map[netip.Addr]string{}
	for range list {
		select {
		case f := <-answers:
			names[f.addr] = f.name
		case <-ctx.Done():
			return names, fmt.Errorf("names: %w", ctx.Err())
		}
	}
	return names, nil
}

func nameOf(ctx context.Context, addr netip.Addr) string {
	names, err := net.DefaultResolver.LookupAddr(ctx, addr.String())
	if err != nil || len(names) == 0 {
		return "" // Most routers have none.
	}
	return names[0]
}

// codeOf drops what isn't the code of a country.
func codeOf(s string) string {
	if len(s) != 2 {
		return ""
	}
	return strings.ToUpper(s)
}

// locate asks RIPE NCC.
func locate(ctx context.Context, source string, list []netip.Addr) (map[netip.Addr]Located, error) {
	texts := make([]string, len(list))
	for i, a := range list {
		texts[i] = a.String()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source+"?client=crayonkat&resources="+url.QueryEscape(strings.Join(texts, ",")), nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	var answer struct {
		Data map[string]*struct {
			Type          string  `json:"type"`
			City          string  `json:"cityName"`
			Country       string  `json:"countryName"`
			Code          string  `json:"countryCodeAlpha2"`
			Lat           float64 `json:"latitude"`
			Lon           float64 `json:"longitude"`
			Contributions map[string]struct {
				MinRTT float64 `json:"minRtt"`
			} `json:"contributions"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&answer); err != nil {
		return nil, fmt.Errorf("%s: %w", req.URL.Host, err)
	}
	found := map[netip.Addr]Located{}
	for text, d := range answer.Data {
		addr, err := netip.ParseAddr(text)
		if err != nil || d == nil || d.Type != "city" || d.City == "" || len(d.City) > 60 || !utf8.ValidString(d.City) || len(d.Country) > 60 {
			continue // A country alone is too big to put on a map.
		}
		at := Located{City: d.City, Country: d.Country, Code: codeOf(d.Code), Spot: places.Spot{Lat: d.Lat, Lon: d.Lon}}
		if !at.Valid() {
			continue
		}
		for _, engine := range []string{"latency", "single-radius", "simple-anycast", "ixp"} {
			c, ok := d.Contributions[engine]
			at.Measured = at.Measured || ok
			at.Nearest = max(at.Nearest, c.MinRTT)
		}
		found[addr] = at
	}
	return found, nil
}
