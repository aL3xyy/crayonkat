package status

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/visitor"
)

func TestTargetFrom(t *testing.T) {
	tests := []struct {
		kind, address, want string
	}{
		// People type addresses the way a browser shows them.
		{"website", "example.com", "https://example.com"},
		{"website", " example.com/health ", "https://example.com/health"},
		{"website", "http://192.168.1.20:8096", "http://192.168.1.20:8096"},
		{"port", "db.internal:5432", "tcp://db.internal:5432"},
		// A scheme typed out of habit isn't doubled.
		{"port", "tcp://db.internal:5432", "tcp://db.internal:5432"},
		{"dns", "example.com", "dns://example.com"},
		// Certificates live on 443 unless said otherwise.
		{"cert", "example.com", "tls://example.com:443"},
		{"cert", "example.com:8443", "tls://example.com:8443"},
		{"cert", "https://example.com", "tls://example.com:443"},
		// Empty stays empty, so validation says "no target" instead of "no host".
		{"website", "  ", ""},
	}
	for _, tt := range tests {
		if got := targetFrom(tt.kind, tt.address); got != tt.want {
			t.Errorf("targetFrom(%q, %q) = %q, want %q", tt.kind, tt.address, got, tt.want)
		}
	}
}

func TestIntervalOptions(t *testing.T) {
	values := func(opts []option) (all []string, selected string) {
		for _, o := range opts {
			all = append(all, o.Value)
			if o.Selected {
				selected = o.Value
			}
		}
		return all, selected
	}
	tests := []struct {
		name         string
		current      string
		wantValues   []string
		wantSelected string
	}{
		{"a listed one", "1h",
			[]string{"10s", "30s", "1m", "5m", "15m", "1h", "6h", "12h", "24h"}, "1h"},
		// From a hand-edited file: added and selected, so saving the form
		// never changes it quietly.
		{"not listed", "45s",
			[]string{"10s", "30s", "1m", "5m", "15m", "1h", "6h", "12h", "24h", "45s"}, "45s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, sel := values(intervalOptions(tt.current))
			if !slices.Equal(got, tt.wantValues) || sel != tt.wantSelected {
				t.Errorf("options = %v, selected %q; want %v, %q", got, sel, tt.wantValues, tt.wantSelected)
			}
		})
	}
}

func TestSplitTarget(t *testing.T) {
	tests := []struct {
		target, kind, address string
	}{
		{"https://example.com", "website", "https://example.com"},
		{"http://192.168.1.20:8096", "website", "http://192.168.1.20:8096"},
		{"tcp://db:5432", "port", "db:5432"},
		{"dns://example.com", "dns", "example.com"},
		{"tls://example.com:443", "cert", "example.com:443"},
	}
	for _, tt := range tests {
		kind, address := splitTarget(tt.target)
		if kind != tt.kind || address != tt.address {
			t.Errorf("splitTarget(%q) = %q, %q; want %q, %q", tt.target, kind, address, tt.kind, tt.address)
		}
		// Editing and saving without changes gives back the same target.
		if back := targetFrom(kind, address); back != tt.target {
			t.Errorf("round trip of %q = %q", tt.target, back)
		}
	}
}

// adminServer is the whole handler with the dashboard on, over a temporary
// monitors file.
func adminServer(t *testing.T, start ...scheduler.Monitor) (http.Handler, *Monitors) {
	t.Helper()
	m, _, _ := newTestMonitors(t, start...)
	store := NewStore(start)
	m.apply = func(list []scheduler.Monitor, r scheduler.Rename) error { store.SetMonitors(list, r); return nil }
	return Handler(store, Options{Monitors: m}), m
}

// do sends one request from this machine, the way a browser on it would.
func do(h http.Handler, method, path string, form url.Values) *httptest.ResponseRecorder {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	r := httptest.NewRequest(method, path, body)
	r.Host = "127.0.0.1:8080"
	r.RemoteAddr = "127.0.0.1:50000"
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestAdminPages(t *testing.T) {
	h, _ := adminServer(t, mon("blog"), scheduler.Monitor{Name: "a/b c", Target: "tcp://db.internal:5432", Interval: 45 * time.Second})
	tests := []struct {
		path     string
		wantCode int
		want     []string
	}{
		// The dashboard is local-only, so it may show targets.
		{"/admin", http.StatusOK, []string{"blog", "https://blog.example", "db.internal:5432", "Add monitor"}},
		{"/admin/new", http.StatusOK, []string{"Add monitor", `name="address"`,
			// From 10s up to a day, a minute picked for a new one.
			`<option value="10s">`, `<option value="1m" selected>`, `<option value="24h">`}},
		// Names can hold anything, so they're escaped in URLs.
		{"/admin/monitors/a%2Fb%20c/edit", http.StatusOK, []string{`value="a/b c"`, `value="db.internal:5432"`,
			`<option value="45s" selected>`}},
		{"/admin/monitors/nope/edit", http.StatusNotFound, nil},
		// The status page links to the dashboard when it's on.
		{"/", http.StatusOK, []string{`href="/admin"`}},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := do(h, "GET", tt.path, nil)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			for _, w := range tt.want {
				if !strings.Contains(rec.Body.String(), w) {
					t.Errorf("page is missing %q", w)
				}
			}
		})
	}
}

func TestAdminForms(t *testing.T) {
	form := func(name, kind, address, interval string) url.Values {
		return url.Values{"name": {name}, "kind": {kind}, "address": {address}, "interval": {interval}}
	}
	tests := []struct {
		name       string
		method     string
		path       string
		form       url.Values
		wantCode   int
		wantList   []string
		wantInBody []string
	}{
		{"add", "POST", "/admin/monitors", form("api", "dns", "api.example", "1m"),
			http.StatusSeeOther, []string{"api", "blog", "shop"}, nil},
		{"edit", "POST", "/admin/monitors/blog", form("blog2", "website", "blog.example", "30s"),
			http.StatusSeeOther, []string{"blog2", "shop"}, nil},
		{"delete", "POST", "/admin/monitors/shop/delete", nil,
			http.StatusSeeOther, []string{"blog"}, nil},
		{"move", "POST", "/admin/monitors/blog/move", url.Values{"after": {"shop"}},
			http.StatusSeeOther, []string{"shop", "blog"}, nil},
		{"move to top", "POST", "/admin/monitors/shop/move", nil,
			http.StatusSeeOther, []string{"shop", "blog"}, nil},
		{"move after missing", "POST", "/admin/monitors/blog/move", url.Values{"after": {"gone"}},
			http.StatusNotFound, []string{"blog", "shop"}, nil},
		// Bad input: the form comes back with the error next to the field
		// and what was typed still in it.
		{"bad address", "POST", "/admin/monitors", form("api", "port", "no-port-here", "1m"),
			http.StatusUnprocessableEntity, []string{"blog", "shop"}, []string{`value="no-port-here"`, `class="err"`}},
		{"name taken", "POST", "/admin/monitors", form("shop", "dns", "x.example", "1m"),
			http.StatusUnprocessableEntity, []string{"blog", "shop"}, []string{"already has this name"}},
		{"bad interval", "POST", "/admin/monitors", form("api", "dns", "x.example", "soon"),
			http.StatusUnprocessableEntity, []string{"blog", "shop"}, []string{`class="err"`}},
		{"edit missing", "POST", "/admin/monitors/nope", form("nope", "dns", "x.example", "1m"),
			http.StatusNotFound, []string{"blog", "shop"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := adminServer(t, mon("blog"), mon("shop"))
			rec := do(h, tt.method, tt.path, tt.form)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d\n%s", rec.Code, tt.wantCode, rec.Body)
			}
			// After a save the browser goes back to the list, so a refresh
			// doesn't send the form again.
			if rec.Code == http.StatusSeeOther && rec.Header().Get("Location") != "/admin" {
				t.Errorf("redirect to %q, want /admin", rec.Header().Get("Location"))
			}
			if got := names(m.List()); !slices.Equal(got, tt.wantList) {
				t.Errorf("monitors = %v, want %v", got, tt.wantList)
			}
			for _, w := range tt.wantInBody {
				if !strings.Contains(rec.Body.String(), w) {
					t.Errorf("form is missing %q", w)
				}
			}
		})
	}
}

// Only new names have a limit. One from before still works, or nobody could
// change anything else about that monitor.
func TestAdminLongName(t *testing.T) {
	fits, tooLong, old := strings.Repeat("ü", 100), strings.Repeat("ü", 101), strings.Repeat("o", 150)
	for _, tt := range []struct {
		name, path, typed string
		wantCode          int
	}{
		{"new", "/admin/monitors", fits, http.StatusSeeOther},
		{"new, too long", "/admin/monitors", tooLong, http.StatusUnprocessableEntity},
		{"new, spaces don't count", "/admin/monitors", fits + "   ", http.StatusSeeOther},
		{"the old one stays", "/admin/monitors/" + old, old, http.StatusSeeOther},
		{"the old one gets another long one", "/admin/monitors/" + old, tooLong, http.StatusUnprocessableEntity},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := adminServer(t, mon(old))
			rec := do(h, "POST", tt.path, url.Values{"name": {tt.typed}, "kind": {"website"}, "address": {"x.example"}, "interval": {"5m"}})
			if rec.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if rec.Code == http.StatusUnprocessableEntity && !strings.Contains(rec.Body.String(), "100 characters") {
				t.Error("the form doesn't say why")
			}
		})
	}
}

func TestAdminSecurity(t *testing.T) {
	tests := []struct {
		name     string
		host     string
		header   map[string]string
		method   string
		wantCode int
	}{
		{"local GET", "127.0.0.1:8080", nil, "GET", http.StatusOK},
		{"localhost name", "localhost:8080", nil, "GET", http.StatusOK},
		{"ipv6 loopback", "[::1]:8080", nil, "GET", http.StatusOK},
		// DNS rebinding: a site's own domain pointed at 127.0.0.1. The Host
		// header still carries that domain.
		{"foreign host", "evil.example:8080", nil, "GET", http.StatusForbidden},
		// A form on another site posting to this one.
		{"cross-site POST", "127.0.0.1:8080", map[string]string{"Sec-Fetch-Site": "cross-site"}, "POST", http.StatusForbidden},
		{"cross-origin POST", "127.0.0.1:8080", map[string]string{"Origin": "https://evil.example"}, "POST", http.StatusForbidden},
		// A proxy on this machine (nginx, a tunnel) can forward with Host
		// 127.0.0.1, but it marks what it forwards.
		{"behind a proxy", "127.0.0.1:8080", map[string]string{"X-Forwarded-For": "203.0.113.9"}, "GET", http.StatusForbidden},
		{"behind cloudflared", "127.0.0.1:8080", map[string]string{"Cf-Connecting-IP": "203.0.113.9"}, "GET", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := adminServer(t, mon("blog"))
			path := "/admin"
			if tt.method == "POST" {
				path = "/admin/monitors/blog/delete"
			}
			r := httptest.NewRequest(tt.method, path, nil)
			r.Host = tt.host
			r.RemoteAddr = "127.0.0.1:50000"
			for k, v := range tt.header {
				r.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if tt.wantCode == http.StatusForbidden && len(m.List()) != 1 {
				t.Error("a refused request still changed the monitors")
			}
		})
	}
}

// Everyone who's logged in on this PC can reach 127.0.0.1. Another account sees
// what any visitor sees, and nothing they send counts.
func TestAdminOtherAccount(t *testing.T) {
	h, m := adminServer(t, mon("blog"))
	visit := func(ctx context.Context, method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, method, path, nil)
		r.Host, r.RemoteAddr = "127.0.0.1:8080", "127.0.0.1:50000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	them := visitor.As(t.Context(), true)
	for _, page := range []string{"/admin", "/admin/alerts", "/admin/new"} {
		if rec := visit(them, "GET", page); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "another Windows account") {
			t.Errorf("%s: %d %s", page, rec.Code, rec.Body)
		}
	}
	if rec := visit(them, "POST", "/admin/monitors/blog/delete"); rec.Code != http.StatusForbidden || len(m.List()) != 1 {
		t.Errorf("delete: %d, %d monitors left", rec.Code, len(m.List()))
	}
	if rec := visit(them, "GET", "/"); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `href="/admin"`) {
		t.Errorf("status page: %d, or it links to the dashboard", rec.Code)
	}
	if rec := visit(them, "GET", "/m/blog"); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "blog.example") {
		t.Errorf("details: %d, or they show the address", rec.Code)
	}
	if rec := visit(visitor.As(t.Context(), false), "GET", "/admin"); rec.Code != http.StatusOK {
		t.Errorf("my own account: %d", rec.Code)
	}
}

func TestFromThisMachine(t *testing.T) {
	tests := []struct {
		name   string
		remote string
		want   bool
	}{
		{"loopback", "127.0.0.1:50000", true},
		{"ipv6 loopback", "[::1]:50000", true},
		// Can't happen while listening on loopback, but it costs nothing to check.
		{"another device", "192.168.1.30:50000", false},
	}
	for _, tt := range tests {
		r := httptest.NewRequest("GET", "/admin", nil)
		r.Host, r.RemoteAddr = "127.0.0.1:8080", tt.remote
		if got := fromThisMachine(r); got != tt.want {
			t.Errorf("%s: fromThisMachine() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestAdminOff(t *testing.T) {
	// Without a Monitors (not on loopback, no login yet) there's no dashboard.
	h := Handler(NewStore(nil), Options{})
	for _, path := range []string{"/admin", "/admin/new"} {
		if rec := do(h, "GET", path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	if rec := do(h, "GET", "/", nil); strings.Contains(rec.Body.String(), `href="/admin"`) {
		t.Error("status page links to a dashboard that's off")
	}
}

// Like the status page, the dashboard must not show a check from before
// CrayonKat was off as the current state.
func TestAdminListState(t *testing.T) {
	ms := monitors("old", "fresh")
	s := NewStore(ms)
	res := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonRefused}
	s.Record("old", res, time.Now().Add(-time.Hour))
	s.Record("fresh", res, time.Now())
	body := do(Handler(s, Options{Monitors: NewMonitors("", ms, nil)}), "GET", "/admin", nil).Body.String()
	for _, want := range []string{"</i>Waiting</span>", "</i>Down</span>"} {
		if n := strings.Count(body, want); n != 1 {
			t.Errorf("list has %q %d times, want once", want, n)
		}
	}
}

// The version is on every dashboard page, for bug reports; the folder on the
// main one, for backups. Public pages show neither: a version tells strangers
// which bugs to try.
func TestAdminAbout(t *testing.T) {
	m, _, _ := newTestMonitors(t, mon("blog"))
	h := Handler(NewStore([]scheduler.Monitor{mon("blog")}), Options{Monitors: m, Alerts: newTestControl(t, ""), Version: "v1.2.3", Folder: "/home/me/crayonkat"})
	tests := []struct {
		path            string
		version, folder bool
	}{
		{"/admin", true, true},
		{"/admin/new", true, false},
		{"/admin/monitors/blog/edit", true, false},
		{"/admin/alerts", true, false},
		{"/", false, false},
		{"/m/blog", false, false},
	}
	for _, tt := range tests {
		res := do(h, "GET", tt.path, nil)
		if res.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", tt.path, res.Code)
		}
		body := res.Body.String()
		if got := strings.Contains(body, "CrayonKat 1.2.3"); got != tt.version {
			t.Errorf("GET %s shows the version: %v, want %v", tt.path, got, tt.version)
		}
		if got := strings.Contains(body, "/home/me/crayonkat"); got != tt.folder {
			t.Errorf("GET %s shows the folder: %v, want %v", tt.path, got, tt.folder)
		}
	}
}

func TestAdminExpect(t *testing.T) {
	web := func(kind, code, text string) url.Values {
		return url.Values{"name": {"api"}, "kind": {kind}, "address": {"api.example:443"}, "interval": {"1m"}, "expect-status": {code}, "expect-text": {text}}
	}
	tests := []struct {
		name string
		form url.Values
		want probe.Expect
		// In the form that comes back with an error.
		wantInBody []string
	}{
		{"both", web("website", " 401 ", "log in"), probe.Expect{Status: 401, Text: "log in"}, nil},
		{"none", web("website", "", ""), probe.Expect{}, nil},
		// The fields are hidden for other types, but still sent.
		{"left over from another type", web("port", "nope", "log in"), probe.Expect{}, nil},
		{"not a number", web("website", "ok", "log in"), probe.Expect{}, []string{`id="expect-status-err"`, `value="ok"`, `value="log in"`}},
		{"zero", web("website", "0", ""), probe.Expect{}, []string{`id="expect-status-err"`}},
		{"a redirect", web("website", "301", ""), probe.Expect{}, []string{`id="expect-status-err"`, "CrayonKat follows redirects"}},
		// Not cut off quietly: the file would have refused it too.
		{"space at the end", web("website", "", "log in "), probe.Expect{}, []string{`id="expect-text-err"`, `value="log in "`}},
		{"only spaces", web("website", "", "  "), probe.Expect{}, []string{`id="expect-text-err"`}},
		{"too long", web("website", "", strings.Repeat("a", 201)), probe.Expect{}, []string{`id="expect-text-err"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := adminServer(t)
			rec := do(h, "POST", "/admin/monitors", tt.form)
			if tt.wantInBody != nil {
				if rec.Code != http.StatusUnprocessableEntity || len(m.List()) != 0 {
					t.Fatalf("status = %d with %d monitors, want 422 and none", rec.Code, len(m.List()))
				}
				for _, w := range tt.wantInBody {
					if !strings.Contains(rec.Body.String(), w) {
						t.Errorf("form is missing %q", w)
					}
				}
				return
			}
			got, _ := m.Get("api")
			if rec.Code != http.StatusSeeOther || got.Expect != tt.want {
				t.Fatalf("status = %d, expects %+v, want %+v", rec.Code, got.Expect, tt.want)
			}
			// Opening and saving the edit form changes nothing.
			if tt.want.Status != 0 {
				body := do(h, "GET", "/admin/monitors/api/edit", nil).Body.String()
				if !strings.Contains(body, `value="401"`) || !strings.Contains(body, `value="log in"`) {
					t.Error("the edit form lost what's expected")
				}
			}
		})
	}
}

// Another website must not be able to put the dashboard in a frame.
func TestAdminNotInAFrame(t *testing.T) {
	h, _ := adminServer(t, mon("blog"))
	for _, path := range []string{"/admin", "/admin/new", "/admin/monitors/blog/edit", "/admin/nope"} {
		got := do(h, "GET", path, nil).Header()
		if got.Get("Content-Security-Policy") != "frame-ancestors 'none'" || got.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s can be framed: %v", path, got)
		}
	}
}
