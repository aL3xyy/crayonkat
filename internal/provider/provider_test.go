package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestClean(t *testing.T) {
	for about, want := range map[string]string{
		"7922 | US | arin | 1997-02-14 | COMCAST-7922 - Comcast Cable Communications, LLC, US":          "Comcast Cable Communications",
		"3320 | DE | ripencc | 1995-02-23 | DTAG - Deutsche Telekom AG, DE":                             "Deutsche Telekom",
		"2856 | GB | ripencc | 1993-12-22 | BT-UK-AS - British Telecommunications Limited, GB":          "British Telecommunications",
		"1 | IN | apnic | 2006-02-13 | SOME-AS-AP - Some Net Pvt. Ltd. Broadband Internet Provider, IN": "Some Net",
		"2 | FR | ripencc | 1999-03-11 | PROXAD, FR":                                                    "PROXAD",
		"": "",
	} {
		if got := clean(about); got != want {
			t.Errorf("%q: %q, want %q", about, got, want)
		}
	}
}

func TestLookUp(t *testing.T) {
	ip, origin := "203.0.113.77", "64500 | 203.0.113.0/24 | XX | none | 2010-10-27"
	var asked []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cdn-cgi/trace" {
			fmt.Fprintf(w, "h=1.1.1.1\nip=%s\nloc=XX\n", ip)
			return
		}
		name := r.FormValue("name")
		asked = append(asked, name)
		data := origin
		if strings.HasPrefix(name, "AS") {
			data = "64500 | XX | none | 2010-10-27 | EXAMPLE - Example Fiber Ltd., XX"
		}
		fmt.Fprintf(w, `{"Status":0,"Answer":[{"type":16,"data":%q}]}`, `"`+data+`"`)
	}))
	defer s.Close()
	if got, err := lookUp(t.Context(), s.URL); got != "Example Fiber" || err != nil {
		t.Errorf("%q, %v", got, err)
	}
	// The last part of the address is nobody's business.
	if len(asked) != 2 || asked[0] != "0.113.0.203.origin.asn.cymru.com" {
		t.Errorf("asked for %v", asked)
	}
	origin = "55836 64501 | 203.0.113.0/24 | IN | apnic | 2010-10-27"
	if got, err := lookUp(t.Context(), s.URL); got != "Jio" || err != nil {
		t.Errorf("a known one: %q, %v", got, err)
	}
	for _, bad := range []string{"", "2001:db8::1", "x"} {
		ip = bad
		if got, err := lookUp(t.Context(), s.URL); err == nil {
			t.Errorf("address %q: %q", bad, got)
		}
	}
}

func TestOwners(t *testing.T) {
	var asked atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		switch name := r.FormValue("name"); name {
		case "0.113.0.203.origin.asn.cymru.com", "0.100.51.198.origin.asn.cymru.com":
			fmt.Fprint(w, `{"Answer":[{"type":16,"data":"\"64500 | 203.0.113.0/24 | XX | none | 2010-10-27\""}]}`)
		case "AS64500.asn.cymru.com":
			fmt.Fprint(w, `{"Answer":[{"type":16,"data":"\"64500 | XX | none | 2010-10-27 | EXAMPLE - Example Net Pte Ltd, XX\""}]}`)
		default: // An exchange, its addresses belong to no network.
			fmt.Fprint(w, `{"Status":3}`)
		}
	}))
	defer s.Close()
	at := netip.MustParseAddr
	got, err := owners(t.Context(), s.URL, []netip.Addr{at("203.0.113.1"), at("203.0.113.2"), at("198.51.100.1"), at("192.0.2.1"), at("2001:db8::1")})
	want := Owner{Name: "Example Net", ASN: "64500", Prefix: "203.0.113.0/24"}
	if err != nil || len(got) != 3 || got[at("203.0.113.1")] != want || got[at("203.0.113.2")] != want || got[at("198.51.100.1")].Name != "Example Net" {
		t.Errorf("%+v, %v", got, err)
	}
	if asked.Load() != 4 { // Three networks and one name.
		t.Errorf("%d questions", asked.Load())
	}
	s.Close()
	if _, err := owners(t.Context(), s.URL, []netip.Addr{at("203.0.113.1")}); err == nil {
		t.Error("nobody answered, and no error")
	}
}

func TestName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "provider.json")
	synctest.Test(t, func(t *testing.T) {
		p := New(t.Context(), path)
		asked, answer, fail := 0, "Home Net", error(nil)
		p.lookUp = func(context.Context, string) (string, error) {
			asked++
			name, err := answer, fail
			time.Sleep(time.Second)
			return name, err
		}
		if _, on := p.Name("a"); on || asked != 0 {
			t.Fatal("it has to start off, and ask nobody")
		}
		if err := p.SetOn(true); err != nil {
			t.Fatal(err)
		}
		expect := func(what, network, want string, times int) {
			t.Helper()
			p.Name(network)
			time.Sleep(2 * time.Second)
			if got, _ := p.Name(network); got != want || asked != times {
				t.Errorf("%s: %q after %d questions, want %q after %d", what, got, asked, want, times)
			}
		}
		expect("first", "a", "Home Net", 1)
		expect("again", "a", "Home Net", 1)
		answer = "Phone Net"
		expect("a hotspot", "b", "Phone Net", 2)
		fail = errors.New("no")
		time.Sleep(every)
		expect("a failure keeps the name", "b", "Phone Net", 3)
		time.Sleep(retry)
		fail = nil
		expect("tried again sooner", "b", "Phone Net", 4)
		// A late answer about the network before.
		answer = "Old Net"
		p.Name("c")
		synctest.Wait()
		answer = "New Net"
		expect("late answer", "d", "New Net", 6)
	})
	if !New(t.Context(), path).on {
		t.Error("the switch wasn't saved")
	}
}
