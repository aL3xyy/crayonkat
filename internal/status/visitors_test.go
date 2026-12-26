package status

import (
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// A website can point its own name at 127.0.0.1 and read the pages as if they
// were its own (DNS rebinding). The browser only does that for the same port.
func TestOtherWebsitesCantReadThePages(t *testing.T) {
	m := NewMonitors("", []scheduler.Monitor{mon("blog")}, nil)
	srv := httptest.NewServer(Handler(NewStore(m.List()), Options{Monitors: m, Alerts: newTestControl(t, "")}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, host string
		want       int
	}{
		{"this machine", "127.0.0.1:" + port, http.StatusOK},
		{"localhost", "localhost:" + port, http.StatusOK},
		{"another website", "rebind.example:" + port, http.StatusForbidden},
		// A name can't be pointed anywhere if there is none.
		{"an address", "192.0.2.7:" + port, http.StatusOK},
		{"an IPv6 address", "[2001:db8::7]:" + port, http.StatusOK},
		// Behind a proxy the browser talks to the proxy's port.
		{"a proxy", "status.example.com", http.StatusOK},
		{"a proxy with a port", "status.example.com:8443", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, path := range []string{"/", "/m/blog"} {
				r, err := http.NewRequestWithContext(t.Context(), "GET", srv.URL+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				r.Host = tt.host
				resp, err := srv.Client().Do(r)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != tt.want {
					t.Errorf("%s: got %d, want %d", path, resp.StatusCode, tt.want)
				}
			}
		})
	}
}

// visit opens a page like someone on another computer.
func visit(h http.Handler, path, encodings string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if encodings != "" {
		r.Header.Set("Accept-Encoding", encodings)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestPagesAreCompressed(t *testing.T) {
	m := NewMonitors("", []scheduler.Monitor{mon("blog")}, nil)
	h := Handler(NewStore(m.List()), Options{Monitors: m, Alerts: newTestControl(t, "")})
	for _, path := range []string{"/", "/m/blog"} {
		for encodings, want := range map[string]string{"gzip, deflate, br": "gzip", "br;q=1.0, gzip;q=0.8": "gzip", "": "", "br": "", "gzip;q=0": ""} {
			rec := visit(h, path, encodings)
			if got := rec.Header().Get("Content-Encoding"); got != want {
				t.Errorf("%s with %q: Content-Encoding %q, want %q", path, encodings, got, want)
				continue
			}
			if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
				t.Errorf("%s: a cache in between could give the wrong form to others", path)
			}
			body := io.Reader(rec.Body)
			if want == "gzip" {
				z, err := gzip.NewReader(rec.Body)
				if err != nil {
					t.Fatal(err)
				}
				body = z
			}
			page, err := io.ReadAll(body)
			if err != nil || !strings.HasSuffix(strings.TrimSpace(string(page)), "</html>") || !strings.Contains(string(page), "blog") {
				t.Errorf("%s with %q: not the whole page, %v", path, encodings, err)
			}
		}
	}
	// On the same computer it would only cost time.
	r := httptest.NewRequest("GET", "/", nil)
	r.Host, r.RemoteAddr = "127.0.0.1:8080", "127.0.0.1:50000"
	r.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Errorf("this computer got %q", got)
	}
}

// Strangers share one finished page for a second, so a crowd of them can't
// fill the memory. The person at this computer always gets a new one.
func TestStrangersShareThePage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := NewMonitors("", []scheduler.Monitor{mon("blog")}, nil)
		store := NewStore(m.List())
		h := Handler(store, Options{Monitors: m, Alerts: newTestControl(t, "")})
		before := visit(h, "/", "").Body.String()
		store.Record("blog", probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout}, time.Now())
		if visit(h, "/", "").Body.String() != before {
			t.Error("the page was made twice within a second")
		}
		mine := do(h, "GET", "/", nil).Body.String()
		if mine == before || !strings.Contains(mine, "/admin") {
			t.Error("this computer got the page for strangers")
		}
		time.Sleep(time.Second)
		after := visit(h, "/", "").Body.String()
		if after == before {
			t.Error("still the old page after a second")
		}
		if strings.Contains(after, "/admin") {
			t.Error("a stranger got the menu")
		}
	})
}
