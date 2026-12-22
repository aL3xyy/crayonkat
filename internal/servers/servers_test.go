package servers

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
		if (s.Host == "") != (len(s.Addresses) > 0) {
			t.Errorf("%s needs a host or addresses", s.ID)
		}
		if got := usable(s.Addresses); !slices.Equal(got, s.Addresses) {
			t.Errorf("%s: only %v of %v can be used", s.ID, got, s.Addresses)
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
		gets := 0
		body := `{"pops":{"bom2":{"relays":[{"ipv4":"155.133.1.1"},{"ipv4":"192.168.0.1"}]},"new":{"relays":[{"ipv4":"155.133.9.9"}]},"sgp":{}}}`
		c.get = func(context.Context) ([]byte, error) { gets++; return []byte(body), getErr }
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
		if err := c.Refresh(t.Context()); err != nil || gets != 1 {
			t.Errorf("asked %d times, err %v", gets, err)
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
		if _ = c.Refresh(t.Context()); gets != 2 {
			t.Errorf("asked %d times", gets)
		}
		time.Sleep(retry)
		getErr, body = nil, `<html>`
		if err := c.Refresh(t.Context()); err == nil || gets != 3 {
			t.Errorf("a list that isn't one: err %v, asked %d times", err, gets)
		}
		check("broken list", "cs2-bom2", "155.133.1.1")
	})
}

// slow is a catalog where Valve answers and the lookups never do.
func slow(t *testing.T) *Catalog {
	c := New(filepath.Join(t.TempDir(), "servers.json"))
	c.get = func(context.Context) ([]byte, error) {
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
