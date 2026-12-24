// Package servers is the list of game servers that can be watched.
package servers

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
)

const (
	// valveList has the places a Valve game is played in, with their
	// addresses. It's made for the game itself, so it needs no key.
	valveList = "https://api.steampowered.com/ISteamApps/GetSDRConfig/v1/?appid="
	// maxList is far more than the real one, which is under 100 KB.
	maxList = 4 << 20
	// again is how old the addresses may be before Refresh asks for new ones.
	again = 12 * time.Hour
	// retry is how soon it may try again after it failed.
	retry = time.Minute
	// giveUp is how long one try may take. Without it, a server that never
	// finishes its answer would block every try after it.
	giveUp = 10 * time.Second
	// maxAddresses per server. The second one is asked when the first stops.
	maxAddresses = 4
)

// valveGames are the ones Valve publishes a list for, by the start of their
// IDs, with their number on Steam. The lists were the same in December 2026,
// but nobody promises that.
var valveGames = map[string]string{"cs2": "730", "deadlock": "1422450", "dota2": "570", "tf2": "440"}

// The servers, picked by hand, with the addresses Valve's games had when this
// was built. They're the start, and what's left if Valve's lists go away.
//
//go:embed servers.json
var builtIn []byte

// notPublic are ranges Go's netip has no question for. Some VPNs and proxies
// answer name lookups with them, and then the ping ends on this machine.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // Shared by a provider's customers, and Tailscale.
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), // This and two below: for examples in documents.
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), // For lab tests.
	netip.MustParsePrefix("240.0.0.0/4"),   // Never given out.
}

// public says if a can belong to a server on the internet.
func public(a netip.Addr) bool {
	return a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() &&
		!slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(a) })
}

// Server is a place a game is played in.
type Server struct {
	ID   string `json:"id"`
	Game string `json:"game"`
	City string `json:"city"`
	// StandIn is a server near the game's own, which doesn't answer pings. It
	// says something about the way there, and nothing about the game.
	StandIn bool `json:"stand_in,omitempty"`
	// Near is another server in the same city, to take the addresses from.
	Near string `json:"near,omitempty"`
	// Host is where the addresses come from. Valve's games have none, see valveList.
	Host      string       `json:"host,omitempty"`
	Addresses []netip.Addr `json:"addresses,omitempty"`
}

// Name is how it's called on the pages, like "CS2 Mumbai".
func (s Server) Name() string { return s.Game + " " + s.City }

// Note says whose server it is. A stand-in isn't the game's, so it only says
// where the ping goes.
func (s Server) Note() string {
	switch {
	case s.StandIn:
		return "Ping to " + s.City
	case s.Host == "":
		return "Valve's server"
	case s.Game == "Fortnite":
		return "Epic's server"
	}
	return ""
}

// Owner is the company that runs it.
func (s Server) Owner() string {
	switch {
	case strings.HasSuffix(s.Host, ".amazonaws.com"):
		return "Amazon"
	case strings.HasSuffix(s.Host, ".epicgames.com"):
		return "Epic"
	}
	return "Valve" // Also those with a Near, which is always one of Valve's.
}

// Catalog is the list with addresses that are up to date.
type Catalog struct {
	path   string // Where the newest addresses are saved.
	get    func(ctx context.Context, app string) ([]byte, error)
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)

	refreshing chan struct{} // One at a time. A channel, so waiting can be given up.

	mu     sync.Mutex
	list   []Server
	loaded time.Time // When every address was last up to date.
	tried  time.Time
}

// saved is the file. Only addresses: which servers there are is up to the
// version that's running.
type saved struct {
	Loaded    time.Time               `json:"loaded"`
	Addresses map[string][]netip.Addr `json:"addresses"`
}

// builtInList is servers.json. Copy it before changing anything.
var builtInList = sync.OnceValue(func() []Server {
	var list []Server
	if err := json.Unmarshal(builtIn, &list); err != nil {
		panic("servers.json: " + err.Error()) // A build mistake, a test reads it too.
	}
	return list
})

// Known returns a server of the list by its ID, without fresh addresses.
func Known(id string) (Server, bool) {
	list := builtInList()
	i := slices.IndexFunc(list, func(s Server) bool { return s.ID == id })
	if i < 0 {
		return Server{}, false
	}
	return list[i], true
}

// New returns the catalog with the addresses saved at path, if there are any.
func New(path string) *Catalog {
	c := &Catalog{path: path, list: slices.Clone(builtInList()), get: getValveList, lookup: lookup, refreshing: make(chan struct{}, 1)}
	c.use(nil)
	var s saved
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("saved game server addresses unreadable, using the built-in ones", "file", path, "err", err)
		}
		return c
	}
	c.loaded = s.Loaded
	c.use(s.Addresses)
	return c
}

// use takes new addresses for the servers that have some in m, and hands them
// on to the ones near them. mu must be held, or nobody else have the catalog
// yet.
func (c *Catalog) use(m map[string][]netip.Addr) {
	for i := range c.list {
		if addrs := usable(m[c.list[i].ID]); len(addrs) > 0 {
			c.list[i].Addresses = addrs // A new slice, copies handed out keep theirs.
		}
	}
	for i, s := range c.list {
		if s.Near == "" {
			continue
		}
		if j := slices.IndexFunc(c.list, func(o Server) bool { return o.ID == s.Near }); j >= 0 {
			c.list[i].Addresses = c.list[j].Addresses
		}
	}
}

// usable leaves out what no game server has. A list from the internet mustn't
// be able to point this at someone's home network.
func usable(addrs []netip.Addr) []netip.Addr {
	var ok []netip.Addr
	for _, a := range addrs {
		a = a.Unmap()
		if public(a) && !slices.Contains(ok, a) && len(ok) < maxAddresses {
			ok = append(ok, a)
		}
	}
	return ok
}

// List returns all servers, game by game.
func (c *Catalog) List() []Server {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.list)
}

// Find returns one server.
func (c *Catalog) Find(id string) (Server, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.list, func(s Server) bool { return s.ID == id })
	if i < 0 {
		return Server{}, false
	}
	return c.list[i], true
}

// Refresh gets new addresses if the ones it has are old. What can't be loaded
// keeps its old ones, so a failure is only worth a line in the log.
func (c *Catalog) Refresh(ctx context.Context) error {
	select {
	case c.refreshing <- struct{}{}:
		defer func() { <-c.refreshing }()
	case <-ctx.Done():
		return ctx.Err()
	}
	c.mu.Lock()
	// One without an address is new since the last version.
	missing := slices.ContainsFunc(c.list, func(s Server) bool { return len(s.Addresses) == 0 })
	fresh := time.Since(c.loaded).Abs() < again && !missing || time.Since(c.tried) < retry
	list := slices.Clone(c.list)
	c.mu.Unlock()
	if fresh {
		return nil
	}

	asking, cancel := context.WithTimeout(ctx, giveUp)
	defer cancel()
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		errs  []error
		found = map[string][]netip.Addr{}
	)
	add := func(m map[string][]netip.Addr, err error) {
		mu.Lock()
		defer mu.Unlock()
		for id, addrs := range m {
			found[id] = addrs
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	for game, app := range valveGames {
		wg.Go(func() {
			data, err := c.get(asking, app)
			if err != nil {
				add(nil, fmt.Errorf("load Valve's server list for %s: %w", game, err))
				return
			}
			add(readValveList(game, data))
		})
	}
	hosts := map[string][]string{} // The same one stands in for many games.
	for _, s := range list {
		if s.Host != "" {
			hosts[s.Host] = append(hosts[s.Host], s.ID)
		}
	}
	for host, ids := range hosts {
		wg.Go(func() {
			addrs, err := c.lookup(asking, host)
			if err == nil && len(usable(addrs)) == 0 {
				err = fmt.Errorf("no public address in %v", addrs) // Like 0.0.0.0 from a DNS blocker.
			}
			if err != nil {
				add(nil, fmt.Errorf("look up %s: %w", host, err))
				return
			}
			// In a fixed order, or every refresh would look like a change.
			slices.SortFunc(addrs, netip.Addr.Compare)
			m := map[string][]netip.Addr{}
			for _, id := range ids {
				m[id] = addrs
			}
			add(m, nil)
		})
	}
	wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.use(found)
	err := errors.Join(errs...)
	if err == nil {
		c.loaded = time.Now()
	} else if ctx.Err() == nil {
		// If the caller left early, it wasn't a real try. The next one may ask.
		c.tried = time.Now()
	}
	return errors.Join(err, c.save())
}

// save writes the addresses. mu must be held.
func (c *Catalog) save() error {
	s := saved{Loaded: c.loaded, Addresses: map[string][]netip.Addr{}}
	for _, server := range c.list {
		if len(server.Addresses) > 0 {
			s.Addresses[server.ID] = server.Addresses
		}
	}
	data, err := json.Marshal(s)
	if err == nil {
		err = files.Replace(c.path, data)
	}
	if err != nil {
		return fmt.Errorf("save game server addresses: %w", err)
	}
	return nil
}

func readValveList(game string, data []byte) (map[string][]netip.Addr, error) {
	var list struct {
		Pops map[string]struct {
			Relays []struct {
				IPv4 netip.Addr `json:"ipv4"`
			} `json:"relays"`
		} `json:"pops"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("read Valve's server list for %s: %w", game, err)
	}
	if len(list.Pops) == 0 {
		return nil, fmt.Errorf("read Valve's server list for %s: it's empty", game)
	}
	found := make(map[string][]netip.Addr, len(list.Pops))
	for place, p := range list.Pops {
		for _, r := range p.Relays {
			id := game + "-" + place
			found[id] = append(found[id], r.IPv4)
		}
	}
	return found, nil
}

func getValveList(ctx context.Context, app string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, valveList+app, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(strings.ToLower(resp.Status))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxList+1))
	if err == nil && len(data) > maxList {
		err = errors.New("too big")
	}
	return data, err
}

func lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
}
