package routers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/places"
	"github.com/aL3xyy/crayonkat/internal/provider"
)

var (
	one = netip.MustParseAddr("203.0.113.1")
	two = netip.MustParseAddr("203.0.113.2")
)

func newTestBook(t *testing.T, path string) (b *Book, asked *atomic.Int32) {
	b, asked = New(t.Context(), path), new(atomic.Int32)
	b.nameOf = func(context.Context, netip.Addr) string { return equinix }
	b.owners = func(_ context.Context, list []netip.Addr) (map[netip.Addr]provider.Owner, error) {
		return map[netip.Addr]provider.Owner{one: {Name: "Example Net", ASN: "64500", Prefix: "203.0.113.0/24"}}, nil
	}
	b.locate = func(_ context.Context, list []netip.Addr) (map[netip.Addr]Located, error) {
		asked.Add(int32(len(list)))
		return map[netip.Addr]Located{one: singapore}, nil
	}
	b.check = func(context.Context, netip.Addr, []string) ([]Reply, error) { return nil, nil }
	return b, asked
}

// The pings come last, from the cities the others named. What's known by then
// already shows.
func TestBookCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := newTestBook(t, "")
		var cities []string
		reply := []Reply{{City: "Singapore", Spot: singapore.Spot, MS: 1.5}}
		b.check = func(_ context.Context, a netip.Addr, list []string) ([]Reply, error) {
			time.Sleep(5 * time.Second)
			if a == two {
				return nil, errors.New("too many questions")
			}
			cities = list
			return reply, nil
		}
		b.Look([]netip.Addr{one, two}, []netip.Addr{one, two}, "Dubai")
		time.Sleep(time.Second)
		if f, _ := b.Get(one); f.Located != singapore || !f.Checking || f.Check.Done {
			t.Errorf("while it's pinged: %+v", f)
		}
		time.Sleep(5 * time.Second)
		if f, _ := b.Get(one); f.Checking || !f.Check.Done || !slices.Equal(f.Check.Replies, reply) {
			t.Errorf("after it: %+v", f)
		}
		if want := []string{"Singapore", "Dubai"}; !slices.Equal(cities, want) {
			t.Errorf("pinged from %v, want %v", cities, want)
		}
		if f, _ := b.Get(two); f.Checking || f.Check.Done || f.Name != equinix {
			t.Errorf("after a failed one: %+v", f)
		}
	})
}

func TestCheck(t *testing.T) {
	var body string
	code, polls := 202, 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
			w.WriteHeader(code)
			w.Write([]byte(`{"id":"abc","probesCount":5}`))
			return
		}
		if polls++; polls == 1 {
			w.Write([]byte(`{"status":"in-progress","results":[]}`))
			return
		}
		w.Write([]byte(`{"status":"finished","results":[
			{"probe":{"city":"Singapore","country":"SG","latitude":1.29,"longitude":103.85},"result":{"stats":{"min":251}}},
			{"probe":{"city":"Singapore","country":"SG","latitude":1.29,"longitude":103.85},"result":{"stats":{"min":1.523}}},
			{"probe":{"city":"Delhi","country":"IN","latitude":28.65,"longitude":77.23},"result":{"stats":{"min":76.7}}},
			{"probe":{"city":"Chennai","country":"IN","latitude":13.09,"longitude":80.28},"result":{"stats":{"min":null}}},
			{"probe":{"city":"X","latitude":999,"longitude":0},"result":{"stats":{"min":1}}}]}`))
	}))
	defer s.Close()
	got, err := check(t.Context(), s.URL, time.Millisecond, one, []string{"Singapore", "New Delhi"})
	if err != nil || len(got) != 3 || got[0].City != "Singapore" || got[0].MS != 1.523 || got[1].MS != 76.7 || got[2].City != "Chennai" || got[2].MS != 0 {
		t.Errorf("%+v, %v", got, err) // The fastest of each city, the ones without an answer last.
	}
	if !strings.Contains(body, `"target":"203.0.113.1"`) || !strings.Contains(body, `{"magic":"New Delhi","limit":2}`) {
		t.Errorf("asked: %s", body)
	}
	code = 422 // Nobody there to ask.
	if got, err := check(t.Context(), s.URL, time.Millisecond, one, []string{"X"}); err != nil || got != nil {
		t.Errorf("no computers: %v, %v", got, err)
	}
	code = 429
	if _, err := check(t.Context(), s.URL, time.Millisecond, one, []string{"X"}); err == nil {
		t.Error("too many, and no error")
	}
}

func TestBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routers.json")
	synctest.Test(t, func(t *testing.T) {
		b, asked := newTestBook(t, path)
		if _, ok := b.Get(one); ok {
			t.Error("knows a router nobody asked about")
		}
		b.Look([]netip.Addr{one, two, one, {}}, []netip.Addr{one, two, one, {}}, "Dubai")
		b.Look([]netip.Addr{one}, []netip.Addr{one}, "Dubai") // While the first one runs.
		synctest.Wait()
		f, ok := b.Get(one)
		if !ok || f.Name != equinix || f.Owner.Name != "Example Net" || f.Located != singapore || asked.Load() != 2 {
			t.Errorf("%+v, %v, asked for %d", f, ok, asked.Load())
		}
		if f, ok := b.Get(two); !ok || f.Located.City != "" {
			t.Errorf("one without a place: %+v, %v", f, ok)
		}

		b, asked = newTestBook(t, path) // A restart.
		b.Look([]netip.Addr{one, two}, []netip.Addr{one, two}, "Dubai")
		synctest.Wait()
		if f, ok := b.Get(one); !ok || f.Located != singapore || asked.Load() != 0 {
			t.Errorf("after a restart: %+v, asked for %d", f, asked.Load())
		}
		time.Sleep(keep + time.Hour)
		if f, ok := b.Get(one); ok || f.Located != singapore {
			t.Errorf("too old: %+v, %v", f, ok)
		}
		b.Look([]netip.Addr{one}, []netip.Addr{one}, "Dubai")
		synctest.Wait()
		if asked.Load() != 1 {
			t.Errorf("a month later: asked for %d", asked.Load())
		}
	})
}

// What one source knows counts, also if another one is down. And it's asked
// again next time.
func TestBookFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := newTestBook(t, "")
		works, stuck := b.locate, make(chan struct{})
		defer close(stuck)
		b.locate = func(ctx context.Context, _ []netip.Addr) (map[netip.Addr]Located, error) {
			return nil, errors.New("too many questions")
		}
		var again atomic.Bool
		b.nameOf = func(context.Context, netip.Addr) string {
			if !again.Load() {
				<-stuck // Windows can't be interrupted.
			}
			return ""
		}
		start := time.Now()
		b.Look([]netip.Addr{one}, []netip.Addr{one}, "Dubai")
		time.Sleep(giveUp + time.Second)
		if f, ok := b.Get(one); !ok || f.Owner.ASN != "64500" || f.Located.City != "" {
			t.Errorf("after %v: %+v, %v", time.Since(start), f, ok)
		}
		// Whoever only looks at a route has it asked again too, but not all the time.
		time.Sleep(askAgain)
		if f, ok := b.Get(one); ok || f.Owner.ASN != "64500" {
			t.Errorf("an hour later: %+v, %v", f, ok)
		}
		again.Store(true) // The first one is still stuck, so nameOf itself has to stay.
		b.locate = works
		b.Look([]netip.Addr{one}, []netip.Addr{one}, "Dubai")
		time.Sleep(time.Second)
		if f, _ := b.Get(one); f.Located != singapore {
			t.Errorf("later: %+v", f)
		}
	})
}

func TestBookBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routers.json")
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := New(t.Context(), path).Get(one); ok {
		t.Error("knows something from a broken file")
	}
}

func TestLocate(t *testing.T) {
	code, answer := 200, `{"data":{
		"203.0.113.1":{"type":"city","cityName":"Chennai","countryName":"India","latitude":13.09,"longitude":80.28,"score":43,"contributions":{"worlds":{"score":3},"latency":{"score":9.2,"minRtt":2.368,"confirmations":7}}},
		"203.0.113.2":{"type":"country","countryName":"India","latitude":22,"longitude":79,"contributions":{"latency":{}}},
		"203.0.113.3":{"cityName":"Nowhere","type":"city","latitude":500,"longitude":0},
		"203.0.113.4":null,
		"203.0.113.5":{"type":"city","cityName":"Singapore","countryName":"Singapore","latitude":1.29,"longitude":103.85,"contributions":{"reverse-dns":{"score":5}}},
		"not an address":{"type":"city","cityName":"X","latitude":1,"longitude":1}}}`
	var query string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query().Get("resources")
		w.WriteHeader(code)
		w.Write([]byte(answer))
	}))
	defer s.Close()
	got, err := locate(t.Context(), s.URL, []netip.Addr{one, two})
	if err != nil || len(got) != 2 || query != "203.0.113.1,203.0.113.2" {
		t.Fatalf("%+v, %v, asked for %q", got, err, query)
	}
	want := chennai
	want.Nearest = 2.368
	if got[one] != want || got[netip.MustParseAddr("203.0.113.5")].Measured {
		t.Errorf("%+v", got)
	}
	code = 429
	if _, err := locate(t.Context(), s.URL, []netip.Addr{one}); err == nil {
		t.Error("too many questions, and no error")
	}
	code, answer = 200, "<html>"
	if _, err := locate(t.Context(), s.URL, []netip.Addr{one}); err == nil {
		t.Error("not JSON, and no error")
	}
	if !slices.Contains([]string{"203.0.113.1"}, query) {
		t.Errorf("asked for %q", query)
	}
}

// A router often answers only at a later check. It's pinged from the cities of
// the whole way too, not only from the server's.
func TestBookLateRouter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := newTestBook(t, "")
		b.nameOf = func(context.Context, netip.Addr) string { return "" }
		var cities []string
		b.check = func(_ context.Context, _ netip.Addr, list []string) ([]Reply, error) {
			cities = list
			return nil, nil
		}
		b.Look([]netip.Addr{one}, []netip.Addr{one}, "Dubai")
		synctest.Wait()
		b.Look([]netip.Addr{two}, []netip.Addr{one, two}, "Dubai") // one is known already.
		synctest.Wait()
		if want := []string{"Singapore", "Dubai"}; !slices.Equal(cities, want) {
			t.Errorf("pinged from %v, want %v", cities, want)
		}
	})
}

// The city of the server is always one of them, also at the end of a long way.
func TestBookCities(t *testing.T) {
	b := New(t.Context(), "")
	var way []netip.Addr
	for i, name := range []string{"Chennai", "Mumbai", "Marseille", "Paris", "London", "Frankfurt"} {
		p, ok := places.OfCity(name)
		if !ok {
			t.Fatalf("%s isn't in the list", name)
		}
		a := netip.AddrFrom4([4]byte{203, 0, 113, byte(i)})
		way, b.known[a] = append(way, a), entry{Facts: Facts{Located: Located{City: name, Spot: p.Spot}}}
	}
	for goal, want := range map[string][]string{
		"New York": {"Chennai", "Mumbai", "Marseille", "Paris", "New York"},
		"London":   {"Chennai", "Mumbai", "Marseille", "Paris", "London"},
		"Europe":   {"Chennai", "Mumbai", "Marseille", "Paris", "London"}, // Only a region.
	} {
		if got := b.cities(way, goal); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", goal, got, want)
		}
	}
}

// Only the router with the failure is asked about again. The others would only
// use up the pings of an hour.
func TestBookAsksOnlyWhatFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, asked := newTestBook(t, "")
		stuck, down := make(chan struct{}), true
		defer close(stuck)
		b.nameOf = func(_ context.Context, a netip.Addr) string {
			if a == one {
				<-stuck // A name server that never answers isn't worth another try.
			}
			return ""
		}
		b.owners = func(context.Context, []netip.Addr) (map[netip.Addr]provider.Owner, error) {
			known := map[netip.Addr]provider.Owner{one: {Name: "Example Net"}}
			if down {
				return known, errors.New("no answer for two")
			}
			known[two] = provider.Owner{Name: "Other Net"}
			return known, nil
		}
		var pinged []netip.Addr
		var mu sync.Mutex
		b.check = func(_ context.Context, a netip.Addr, _ []string) ([]Reply, error) {
			mu.Lock()
			defer mu.Unlock()
			pinged = append(pinged, a)
			return []Reply{{City: "Dubai"}}, nil
		}
		way := []netip.Addr{one, two}
		b.Look(way, way, "Dubai")
		time.Sleep(askAgain + time.Minute)
		synctest.Wait()
		if _, ok := b.Get(one); !ok {
			t.Error("one is asked about again")
		}
		if _, ok := b.Get(two); ok {
			t.Error("two isn't")
		}
		down = false
		b.Look(way, way, "Dubai")
		time.Sleep(time.Minute)
		synctest.Wait()
		if f, ok := b.Get(two); !ok || f.Owner.Name != "Other Net" || !f.Check.Done {
			t.Errorf("two: %+v, %v", f, ok)
		}
		if asked.Load() != 3 {
			t.Errorf("asked RIPE for %d, want 3", asked.Load())
		}
		if len(pinged) != 2 {
			t.Errorf("pinged %v", pinged)
		}
		// After a month everything is asked again, the pings too.
		time.Sleep(keep)
		b.Look(way, way, "Dubai")
		time.Sleep(time.Minute)
		synctest.Wait()
		if len(pinged) != 4 {
			t.Errorf("a month later: pinged %v", pinged)
		}
	})
}

// Half an answer isn't one: the number of a network without its name, and old
// pings when the new ones failed.
func TestBookHalfAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := newTestBook(t, "")
		full, down, pings := b.owners, false, 0
		b.owners = func(ctx context.Context, list []netip.Addr) (map[netip.Addr]provider.Owner, error) {
			if down {
				return map[netip.Addr]provider.Owner{one: {ASN: "64500"}}, errors.New("no name")
			}
			return full(ctx, list)
		}
		b.check = func(context.Context, netip.Addr, []string) ([]Reply, error) {
			if pings++; down {
				return nil, errors.New("too many")
			}
			return []Reply{{City: "Dubai", MS: float64(pings)}}, nil
		}
		look := func() (Facts, bool) {
			b.Look([]netip.Addr{one}, []netip.Addr{one}, "Dubai")
			time.Sleep(time.Minute)
			synctest.Wait()
			return b.Get(one)
		}
		look()
		time.Sleep(keep)
		down = true
		if f, _ := look(); f.Owner.Name != "Example Net" || pings != 2 {
			t.Errorf("failed a month later: %+v, %d pings", f, pings)
		}
		time.Sleep(askAgain)
		down = false
		if f, ok := look(); !ok || pings != 3 || f.Check.Replies[0].MS != 3 {
			t.Errorf("an hour after that: %+v, %v, %d pings", f, ok, pings)
		}

		b, _ = newTestBook(t, "")
		b.owners = func(context.Context, []netip.Addr) (map[netip.Addr]provider.Owner, error) {
			return map[netip.Addr]provider.Owner{one: {ASN: "64500"}}, errors.New("no name")
		}
		look()
		time.Sleep(askAgain)
		if _, ok := b.Get(one); ok {
			t.Error("nobody asks for the missing name again")
		}
	})
}

// The pings end after the rest is saved. A page that's open when the month is
// over asks in between, and they have to be sent again too.
func TestBookPingsExpireWithTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := newTestBook(t, "")
		pings := 0
		b.check = func(context.Context, netip.Addr, []string) ([]Reply, error) {
			pings++
			time.Sleep(10 * time.Second)
			return []Reply{{City: "Dubai"}}, nil
		}
		b.Look([]netip.Addr{one}, []netip.Addr{one}, "Dubai")
		time.Sleep(keep + time.Second)
		b.Look([]netip.Addr{one}, []netip.Addr{one}, "Dubai")
		time.Sleep(time.Minute)
		synctest.Wait()
		if pings != 2 {
			t.Errorf("%d pings, want 2", pings)
		}
	})
}
