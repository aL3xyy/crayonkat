package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"github.com/aL3xyy/crayonkat/internal/places"
)

func TestWhere(t *testing.T) {
	var prefix, lat, lon, name string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.String() != "/__down?bytes=0" {
			t.Errorf("asked for %s", r.URL)
		}
		w.Header()[prefix+"Latitude"], w.Header()[prefix+"Longitude"], w.Header()[prefix+"City"] = []string{lat}, []string{lon}, []string{name}
	}))
	defer s.Close()
	for _, tt := range []struct {
		lat, lon, name, want string
		fails                bool
	}{
		{"6.93194", "79.84778", "Colombo", "6.93194 79.84778 Colombo", false},
		{"-23.5475", "-46.6361", "São Paulo", "-23.5475 -46.6361 São Paulo", false},
		{"1", "2", "bad \xff name", "1 2 ", false},
		{"1", "2", "", "1 2 ", false},
		{"", "", "", "", true}, {"95", "0", "x", "", true}, {"x", "0", "x", "", true},
	} {
		lat, lon, name = tt.lat, tt.lon, tt.name
		if got, err := where(t.Context(), s.URL); got != tt.want || (err != nil) != tt.fails {
			t.Errorf("%s, %s: %q, %v, want %q", tt.lat, tt.lon, got, err, tt.want)
		}
	}
	prefix, lat, lon, name = "Cf-Meta-", "1", "2", "Colombo"
	if got, err := where(t.Context(), s.URL); got != "1 2 Colombo" {
		t.Errorf("with the other names: %q, %v", got, err)
	}
}

func TestHome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := NewHome(t.Context())
		h.lookUp = func(_ context.Context, network string) (string, error) {
			if network == "broken" {
				return "", errors.New("no internet")
			}
			return "6.9 79.8 New Town", nil
		}
		if at, _, looking := h.Where("a"); at != nil || !looking {
			t.Errorf("at first: %v, looking: %v", at, looking)
		}
		synctest.Wait()
		if at, city, looking := h.Where("a"); at == nil || *at != (places.Spot{Lat: 6.9, Lon: 79.8}) || city != "New Town" || looking {
			t.Errorf("found: %v, %q, looking: %v", at, city, looking)
		}
		h.Where("broken")
		synctest.Wait()
		if at, _, looking := h.Where("broken"); at != nil || looking {
			t.Errorf("not found: %v, looking: %v", at, looking)
		}
	})
}
