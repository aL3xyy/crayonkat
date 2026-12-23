package provider

import (
	"context"
	_ "embed" // For the cities.
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/aL3xyy/crayonkat/internal/ping"
)

//go:embed cities.txt
var cities string

// Near knows which of Cloudflare's cities answers the pings to 1.1.1.1. That
// address is in all of them, and the provider's network picks one, not always the
// nearest.
type Near struct{ memory }

// NewNear returns a Near that asks once somebody wants to know.
func NewNear(ctx context.Context) *Near {
	return &Near{memory{ctx: ctx, about: "Cloudflare's city", keep: every, retry: retry, lookUp: func(ctx context.Context, _ string) (string, error) { return city(ctx, source) }}}
}

// City returns the city, empty if it isn't known yet. It never waits. network is
// like for Provider.Name.
func (n *Near) City(network string) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.get(network)
}

// direct goes the way the pings go: past a proxy and Net Fusion, whose other line
// can lead to another city. And on a new connection each time, because an open one
// stays with the city it began in.
var direct = &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: (&net.Dialer{Control: ping.Around}).DialContext}}

func city(ctx context.Context, source string) (string, error) {
	trace, err := get(ctx, direct, source+"/cdn-cgi/trace")
	if err != nil {
		return "", err
	}
	code := field(trace, "colo")
	for line := range strings.Lines(cities) {
		if c, name, _ := strings.Cut(strings.TrimSpace(line), " "); c == code {
			return name, nil
		}
	}
	return "", fmt.Errorf("unknown city %q", code)
}

// field is a value in Cloudflare's trace, which has one per line, like colo=FRA.
func field(trace []byte, name string) string {
	for line := range strings.Lines(string(trace)) {
		if k, v, _ := strings.Cut(strings.TrimSpace(line), "="); k == name {
			return v
		}
	}
	return ""
}
