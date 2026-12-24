package servers

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func addrs(list ...string) (a []netip.Addr) {
	for _, s := range list {
		a = append(a, netip.MustParseAddr(s))
	}
	return a
}

func TestBuiltInList(t *testing.T) {
	id := regexp.MustCompile(`^[a-z0-9]+-[a-z0-9]+$`)
	seen := map[string]bool{}
	for _, s := range New(filepath.Join(t.TempDir(), "servers.json")).List() {
		if !id.MatchString(s.ID) || s.City == "" || s.Note() == "" || seen[s.ID] || seen[s.Name()] {
			t.Errorf("%+v: odd ID, a name twice, or something missing", s)
		}
		seen[s.ID], seen[s.Name()] = true, true
		// China Mobile is a provider, but it reads like a server for phones.
		if strings.Contains(s.Name(), "Mobile") {
			t.Errorf("%s: call it CMCC", s.Name())
		}
		if (s.Host == "") != (len(s.Addresses) > 0) {
			t.Errorf("%s needs a host or addresses", s.ID)
		}
		if game, _, _ := strings.Cut(s.ID, "-"); s.Host == "" && s.Near == "" && valveGames[game] == "" {
			t.Errorf("%s: nothing would ever update its addresses", s.ID)
		}
		if got := usable(s.Addresses); !slices.Equal(got, s.Addresses) {
			t.Errorf("%s: only %v of %v can be used", s.ID, got, s.Addresses)
		}
	}
}

// None of these games has servers that answer pings, so they mustn't look like
// the game's own.
func TestStandInGames(t *testing.T) {
	cities := map[string][]string{}
	for _, s := range New(filepath.Join(t.TempDir(), "servers.json")).List() {
		cities[s.Game] = append(cities[s.Game], s.City)
		game, _, _ := strings.Cut(s.ID, "-")
		if own := s.Game == "Fortnite" || valveGames[game] != ""; own == s.StandIn {
			t.Errorf("%s: stand-in is %v", s.Name(), s.StandIn)
		}
	}
	// The official list, without Dammam: nothing there answers.
	want := []string{"Dallas", "Frankfurt", "Oregon", "São Paulo", "Singapore", "Sydney", "Tokyo", "Virginia", "Warsaw"}
	if got := cities["Marvel Rivals"]; !slices.Equal(got, want) {
		t.Errorf("Marvel Rivals in %v, want %v", got, want)
	}
	for _, game := range []string{"PUBG", "The Finals"} {
		if !slices.Contains(cities[game], "Mumbai") {
			t.Errorf("%s isn't in Mumbai: %v", game, cities[game])
		}
	}
	for game, n := range map[string]int{
		"Apex Legends": 9, "ARC Raiders": 15, "Battlefield 6": 25, "Delta Force": 19, "EA FC": 26, "Escape from Tarkov": 12,
		"League of Legends": 11, "Overwatch": 10, "R6 Siege": 12, "Rocket League": 18,
	} {
		if len(cities[game]) != n {
			t.Errorf("%s in %d cities, want %d: %v", game, len(cities[game]), n, cities[game])
		}
	}
	if !slices.Equal(cities["Dota 2"], cities["Deadlock"]) {
		t.Errorf("Valve runs both in the same places, but Dota 2 is in %v", cities["Dota 2"])
	}
}

// A city is the same place for every game, or two of them would show different
// pings to it.
func TestOneTargetPerCity(t *testing.T) {
	target := map[string]string{}
	for _, s := range New(filepath.Join(t.TempDir(), "servers.json")).List() {
		if !s.StandIn {
			continue
		}
		to := s.Host + s.Near
		if was := target[s.City]; was != "" && was != to {
			t.Errorf("%s goes to %s, others in that city to %s", s.Name(), to, was)
		}
		target[s.City] = to
	}
}

// The same host stands in for many games. It's looked up once.
func TestOneLookupPerHost(t *testing.T) {
	c := New(filepath.Join(t.TempDir(), "servers.json"))
	c.get = func(context.Context, string) ([]byte, error) { return nil, errors.New("not now") }
	var mu sync.Mutex
	asked := map[string]int{}
	c.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		asked[host]++
		return addrs("35.0.0.1"), nil
	}
	_ = c.Refresh(t.Context())
	if n := asked["dynamodb.ap-south-1.amazonaws.com"]; n != 1 {
		t.Errorf("Mumbai was looked up %d times", n)
	}
	for _, id := range []string{"valorant-mumbai", "pubg-mumbai", "finals-mumbai"} {
		if s, _ := c.Find(id); !slices.Equal(s.Addresses, addrs("35.0.0.1")) {
			t.Errorf("%s has %v", id, s.Addresses)
		}
	}
}

func TestUsable(t *testing.T) {
	got := usable(append(addrs("192.168.1.1", "127.0.0.1", "10.0.0.1", "0.0.0.0", "224.0.0.1", "169.254.1.1", "100.64.0.1", "198.18.0.5", "240.0.0.1", "192.0.2.1", "2001:db8::1", "::ffff:155.133.224.20", "155.133.224.20", "155.133.224.21"), netip.Addr{}))
	if want := addrs("155.133.224.20", "155.133.224.21"); !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

func TestRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "servers.json")
		c := New(path)
		var getErr, lookupErr error
		var gets atomic.Int32 // One for each of Valve's games, at the same time.
		all := int32(len(valveGames))
		body := `{"pops":{"dfw":{"relays":[{"ipv4":"155.133.3.3"}]},"bom2":{"relays":[{"ipv4":"155.133.1.1"},{"ipv4":"192.168.0.1"}]},"new":{"relays":[{"ipv4":"155.133.9.9"}]},"sgp":{}}}`
		c.get = func(_ context.Context, app string) ([]byte, error) {
			gets.Add(1)
			if app == valveGames["tf2"] { // It moved, the others didn't.
				return []byte(strings.ReplaceAll(body, "155.133.1.1", "155.133.2.2")), getErr
			}
			return []byte(body), getErr
		}
		c.lookup = func(context.Context, string) ([]netip.Addr, error) {
			return addrs("35.0.0.2", "35.0.0.1"), lookupErr
		}
		check := func(when, id string, want ...string) {
			t.Helper()
			if s, ok := c.Find(id); !ok || !slices.Equal(s.Addresses, addrs(want...)) {
				t.Errorf("%s: %s has %v, want %v", when, id, s.Addresses, want)
			}
		}
		singapore, _ := c.Find("cs2-sgp")

		if err := c.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		check("first", "cs2-bom2", "155.133.1.1")
		check("first", "deadlock-bom2", "155.133.1.1")
		check("first", "dota2-bom2", "155.133.1.1")
		check("first", "tf2-bom2", "155.133.2.2")
		check("first", "valorant-dallas", "155.133.3.3") // From CS2 Dallas.
		check("first", "fortnite-asia", "35.0.0.1", "35.0.0.2")
		if s, _ := c.Find("cs2-sgp"); !slices.Equal(s.Addresses, singapore.Addresses) {
			t.Error("a place without addresses lost the ones it had")
		}
		if _, ok := c.Find("cs2-new"); ok {
			t.Error("a place nobody picked for the list is on it")
		}

		// A restart keeps them, and nobody is asked again so soon.
		get, lookup := c.get, c.lookup
		c = New(path)
		c.get, c.lookup = get, lookup
		check("after a restart", "cs2-bom2", "155.133.1.1")
		check("after a restart", "valorant-dallas", "155.133.3.3")
		if err := c.Refresh(t.Context()); err != nil || gets.Load() != all {
			t.Errorf("asked %d times, err %v", gets.Load(), err)
		}

		// Half of it fails: the other half still counts.
		time.Sleep(again)
		getErr = errors.New("no internet")
		c.lookup = func(context.Context, string) ([]netip.Addr, error) { return addrs("35.0.0.9"), nil }
		if err := c.Refresh(t.Context()); !errors.Is(err, getErr) {
			t.Errorf("err = %v", err)
		}
		check("Valve down", "cs2-bom2", "155.133.1.1")
		check("Valve down", "fortnite-asia", "35.0.0.9")

		// It tries again soon, but not every second.
		if _ = c.Refresh(t.Context()); gets.Load() != 2*all {
			t.Errorf("asked %d times", gets.Load())
		}
		time.Sleep(retry)
		getErr, body = nil, `<html>`
		if err := c.Refresh(t.Context()); err == nil || gets.Load() != 3*all {
			t.Errorf("a list that isn't one: err %v, asked %d times", err, gets.Load())
		}
		check("broken list", "cs2-bom2", "155.133.1.1")
	})
}

// slow is a catalog where Valve answers and the lookups never do.
func slow(t *testing.T) *Catalog {
	c := New(filepath.Join(t.TempDir(), "servers.json"))
	c.get = func(context.Context, string) ([]byte, error) {
		return []byte(`{"pops":{"bom2":{"relays":[{"ipv4":"155.133.1.1"}]}}}`), nil
	}
	c.lookup = func(ctx context.Context, _ string) ([]netip.Addr, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return c
}

// Someone closed the picker halfway. That's no reason to skip the next try.
func TestRefreshCutShort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := slow(t)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		if err := c.Refresh(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v", err)
		}
		if s, _ := c.Find("cs2-bom2"); !slices.Equal(s.Addresses, addrs("155.133.1.1")) {
			t.Errorf("what did arrive is lost: %v", s.Addresses)
		}
		c.lookup = func(context.Context, string) ([]netip.Addr, error) { return addrs("35.0.0.1"), nil }
		if err := c.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		if s, _ := c.Find("fortnite-asia"); len(s.Addresses) != 1 {
			t.Error("the next try was skipped")
		}
	})
}

func TestRefreshGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := slow(t)
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		start := time.Now()
		if err := c.Refresh(ctx); err == nil || time.Since(start) > time.Minute {
			t.Errorf("err %v after %v", err, time.Since(start))
		}
	})
}

// A DNS blocker says 0.0.0.0. Once it's allowed, nobody should wait 12 hours.
func TestLookupBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := slow(t)
		c.lookup = func(context.Context, string) ([]netip.Addr, error) { return addrs("0.0.0.0"), nil }
		if err := c.Refresh(t.Context()); err == nil {
			t.Error("an address nobody can use went through as fine")
		}
		c.lookup = func(context.Context, string) ([]netip.Addr, error) { return addrs("35.0.0.1"), nil }
		time.Sleep(retry)
		if err := c.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		if s, _ := c.Find("fortnite-asia"); len(s.Addresses) != 1 {
			t.Error("not looked up again")
		}
	})
}

func TestBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "servers.json")
	if err := os.WriteFile(path, []byte(`{"addr`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, ok := New(path).Find("cs2-bom2"); !ok || len(s.Addresses) == 0 {
		t.Errorf("%+v", s)
	}
}

// After an update the list can have servers the saved file doesn't know.
func TestNewServerAfterUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := slow(t)
		c.lookup = func(context.Context, string) ([]netip.Addr, error) { return addrs("35.0.0.1"), nil }
		if err := c.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatal(err)
		}
		old := strings.Replace(string(data), `"valorant-tokyo"`, `"gone"`, 1)
		if err := os.WriteFile(c.path, []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		n := New(c.path)
		n.get, n.lookup = c.get, c.lookup
		if err := n.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		if s, _ := n.Find("valorant-tokyo"); len(s.Addresses) != 1 {
			t.Error("waits 12 hours for its address")
		}
	})
}

// The page names whose server it is, and only if that's true.
func TestNote(t *testing.T) {
	c := New(filepath.Join(t.TempDir(), "servers.json"))
	for id, want := range map[string]string{"cs2-bom2": "Valve's server", "fortnite-asia": "Epic's server", "valorant-mumbai": "Ping to Mumbai", "valorant-atlanta": "Ping to Atlanta"} {
		if s, ok := c.Find(id); !ok || s.Note() != want {
			t.Errorf("%s: %q, want %q", id, s.Note(), want)
		}
	}
}

// The README lists every game with its number of servers.
func TestReadme(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme, count := string(b), map[string]int{}
	list := New(filepath.Join(t.TempDir(), "servers.json")).List()
	for _, s := range list {
		count[s.Game]++
	}
	if want := fmt.Sprintf("%d servers for %d games", len(list), len(count)); !strings.Contains(readme, want) {
		t.Errorf("README doesn't say %q", want)
	}
	for game, n := range count {
		logo := "docs/assets/games/" + strings.ReplaceAll(strings.ToLower(game), " ", "-") + ".svg"
		row := regexp.MustCompile(regexp.QuoteMeta(logo) + `"[^|]*\|[^|]+\| (\d+) \|`).FindStringSubmatch(readme)
		if row == nil || row[1] != strconv.Itoa(n) {
			t.Errorf("%s has %d servers, the README's row: %q", game, n, row)
		}
		if _, err := os.Stat("../../" + logo); err != nil {
			t.Error(err)
		}
	}
}
