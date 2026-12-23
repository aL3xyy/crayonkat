package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestCity(t *testing.T) {
	colo := ""
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cdn-cgi/trace" {
			t.Errorf("asked for %s", r.URL)
		}
		fmt.Fprintf(w, "h=1.1.1.1\nip=203.0.113.77\ncolo=%s\nloc=XX\n", colo)
	}))
	defer s.Close()
	for _, tt := range []struct {
		colo, want string
		fails      bool
	}{{"CDG", "Paris", false}, {"FRA", "Frankfurt", false}, {"GRU", "São Paulo", false}, {"XXX", "", true}, {"", "", true}} {
		colo = tt.colo
		if got, err := city(t.Context(), s.URL); got != tt.want || (err != nil) != tt.fails {
			t.Errorf("%q: %q, %v, want %q", tt.colo, got, err, tt.want)
		}
	}
}

func TestCities(t *testing.T) {
	n := 0
	for line := range strings.Lines(cities) {
		n++
		code, name, _ := strings.Cut(strings.TrimSpace(line), " ")
		if len(code) != 3 || name == "" || strings.ContainsAny(name, `,("“”`) {
			t.Errorf("odd line %q", line)
		}
	}
	if n < 300 {
		t.Errorf("only %d cities", n)
	}
}

func TestNear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n, asked := NewNear(t.Context()), 0
		n.lookUp = func(context.Context, string) (string, error) { asked++; return fmt.Sprint("City ", asked), nil }
		synctest.Wait()
		if asked != 0 {
			t.Error("asked before anyone wanted to know")
		}
		n.City("a")
		synctest.Wait()
		if got := n.City("a"); got != "City 1" || asked != 1 {
			t.Errorf("%q after %d questions", got, asked)
		}
		time.Sleep(every) // The provider's network can pick another city.
		n.City("a")
		synctest.Wait()
		if got := n.City("a"); got != "City 2" {
			t.Errorf("later: %q", got)
		}
	})
}
