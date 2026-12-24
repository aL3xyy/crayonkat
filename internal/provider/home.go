package provider

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/places"
)

// Home knows about where this connection is. Cloudflare's speed test puts the
// place of the address that asks into its answers. That's the city or one
// nearby, and sometimes only where the provider is.
type Home struct{ memory }

// NewHome returns a Home that asks once somebody wants to know.
func NewHome(ctx context.Context) *Home {
	return &Home{memory{ctx: ctx, about: "the location", keep: 6 * time.Hour, retry: every, lookUp: func(ctx context.Context, _ string) (string, error) {
		return where(ctx, "https://speed.cloudflare.com")
	}}}
}

// Where returns the place and its name, nil if it isn't known. It never waits:
// looking is true until there's a first answer. network is like for
// Provider.Name.
func (h *Home) Where(network string) (at *places.Spot, city string, looking bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	answer := h.get(network)
	if answer == "" {
		return nil, "", !h.failed
	}
	at = &places.Spot{}
	var rest string
	if _, err := fmt.Sscan(answer, &at.Lat, &at.Lon); err != nil {
		return nil, "", false
	}
	_, rest, _ = strings.Cut(answer, " ")
	_, city, _ = strings.Cut(rest, " ")
	return at, city, false
}

// where asks for no data, only for what comes with it.
func where(ctx context.Context, source string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source+"/__down?bytes=0", nil)
	if err != nil {
		return "", err
	}
	resp, err := direct.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	// It announces them as "cf-meta-latitude" and sends "latitude".
	about := func(name string) string { return cmp.Or(resp.Header.Get(name), resp.Header.Get("cf-meta-"+name)) }
	lat, lon, city := about("latitude"), about("longitude"), about("city")
	var at places.Spot
	if _, err := fmt.Sscan(lat+" "+lon, &at.Lat, &at.Lon); err != nil || !at.Valid() {
		return "", errors.New("no place in the answer")
	}
	if !utf8.ValidString(city) || len(city) > 60 {
		city = ""
	}
	return fmt.Sprint(at.Lat, " ", at.Lon, " ", city), nil
}
