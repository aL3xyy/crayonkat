package status

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

func TestHandler(t *testing.T) {
	s := NewStore(monitors("blog", "shop"))
	s.Record("shop", probe.Result{Target: "tcp://db.internal:5432", Status: probe.StatusDown, Reason: probe.ReasonRefused}, time.Now())
	h := Handler(s, Options{})

	tests := []struct {
		method, path string
		wantCode     int
	}{
		{"GET", "/", http.StatusOK},
		// Only the page itself: browsers ask for /favicon.ico, and nothing
		// else should get the page back.
		{"GET", "/favicon.ico", http.StatusNotFound},
		{"POST", "/", http.StatusMethodNotAllowed},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantCode)
			}
		})
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	body := rec.Body.String()
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}
	for _, want := range []string{"blog", "shop", "shop is", "Down", "The connection was refused",
		// Without JavaScript the page still refreshes, the old way.
		`<noscript><meta http-equiv="refresh" content="30"></noscript>`} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	// Targets can be internal hosts, and the page may be public.
	if strings.Contains(body, "db.internal") {
		t.Error("page shows a target")
	}
}

// Right after a restart only old checks are known. Both pages show them, and
// neither claims that the site is down now.
func TestHandlerOldChecks(t *testing.T) {
	s := NewStore(monitors("shop"))
	old := time.Now().Add(-73 * time.Hour)
	s.Record("shop", probe.Result{Status: probe.StatusUp, Latency: time.Second}, old.Add(-time.Minute))
	for i := range 2 {
		s.Record("shop", probe.Result{Status: probe.StatusDown, Reason: probe.ReasonRefused}, old.Add(time.Duration(i)*time.Second))
	}
	for _, path := range []string{"/", "/m/shop"} {
		rec := httptest.NewRecorder()
		Handler(s, Options{}).ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		body := rec.Body.String()
		for _, want := range []string{"Waiting", "no recent check", "3d ago", "still down at the last check", "sp-waiting"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s is missing %q", path, want)
			}
		}
		for _, never := range []string{"No checks yet", "shop is", "Now, since"} {
			if strings.Contains(body, never) {
				t.Errorf("%s shows %q", path, never)
			}
		}
	}
}

func TestHandlerLinks(t *testing.T) {
	ms := []scheduler.Monitor{
		{Name: "shop", Target: "https://shop.example", Interval: 30 * time.Second},
		{Name: "db", Target: "tcp://db.internal:5432", Interval: 30 * time.Second},
	}
	s := NewStore(ms)
	for _, m := range ms {
		s.Record(m.Name, probe.Result{Target: m.Target, Status: probe.StatusUp}, time.Now())
	}

	tests := []struct {
		name      string
		showLinks bool
		want      []string
		never     []string
	}{
		// The page may be public, so by default no address shows up at all.
		{"links off", false, nil, []string{"shop.example", "db.internal"}},
		// The owner opted in: web addresses are linked, internal ones still hidden.
		{"links on", true, []string{`href="https://shop.example"`}, []string{"db.internal"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Handler(s, Options{ShowLinks: tt.showLinks}).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
			body := rec.Body.String()
			for _, w := range tt.want {
				if !strings.Contains(body, w) {
					t.Errorf("page is missing %q", w)
				}
			}
			for _, n := range tt.never {
				if strings.Contains(body, n) {
					t.Errorf("page shows %q", n)
				}
			}
		})
	}
}

// Every page has the cat that draws, but Connection and Net Fusion have their own.
func TestHandlerCat(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	page := func(path string, status probe.Status, measuring bool) string {
		s := NewStore(nil)
		if status != "" {
			s = NewStore(monitors("blog"))
			s.Record("blog", probe.Result{Status: status}, time.Now())
		}
		c := &fakeConnection{status: connection.Status{On: measuring}}
		h := Handler(s, Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}})
		return do(h, "GET", path, nil).Body.String()
	}
	tests := []struct {
		name string
		body string
		want string
	}{
		{"all up", page("/", probe.StatusUp, true), "draw"},
		{"down", page("/", probe.StatusDown, true), "draw"},
		{"degraded", page("/", probe.StatusDegraded, true), "draw"},
		{"no monitors", page("/", "", true), "draw"},
		{"empty dashboard", page("/admin", "", true), "draw"},
		{"connection", page("/admin/connection", "", true), "play"},
		{"connection off", page("/admin/connection", "", false), "sleep"},
	}
	for _, tt := range tests {
		// Only one is sent, the others would be dead weight.
		got := regexp.MustCompile(`class="cat cat-(\w+)"`).FindAllStringSubmatch(tt.body, -1)
		if len(got) != 1 || got[0][1] != tt.want {
			t.Errorf("%s: cats are %v, want %s", tt.name, got, tt.want)
		}
	}
}

func TestHandlerEscapesNames(t *testing.T) {
	// Names come from the monitors file, but the page must never run them.
	s := NewStore(monitors("<script>alert(1)</script>"))
	rec := httptest.NewRecorder()
	Handler(s, Options{}).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if strings.Contains(rec.Body.String(), "<script>alert(1)") {
		t.Error("monitor name is not escaped")
	}
}

// Every font the page asks for has to be in the program, or it silently
// falls back to another one.
func TestFonts(t *testing.T) {
	h := Handler(NewStore(nil), Options{})
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	urls := regexp.MustCompile(`/fonts/[\w.-]+`).FindAllString(get("/").Body.String(), -1)
	if len(urls) == 0 {
		t.Fatal("the page asks for no font")
	}
	for _, url := range urls {
		rec := get(url)
		if ct := rec.Header().Get("Content-Type"); rec.Code != http.StatusOK || ct != "font/woff2" {
			t.Errorf("%s = %d, %s", url, rec.Code, ct)
		}
		if !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s is loaded again on every refresh", url)
		}
	}
	for _, path := range []string{"/fonts/", "/fonts/nope.woff2"} {
		if rec := get(path); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, rec.Code)
		}
	}
}
