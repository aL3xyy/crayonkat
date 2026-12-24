package status

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/update"
)

// fakeUpdates stands in for update.Watcher.
type fakeUpdates struct {
	status update.Status
	checks int
}

func (f *fakeUpdates) Status() update.Status { return f.status }
func (f *fakeUpdates) SetOn(on bool) error {
	f.status.On = on
	return nil
}
func (f *fakeUpdates) CheckNow(context.Context) error {
	f.checks++
	return f.status.Err
}

func updateServer(t *testing.T, u Updates) http.Handler {
	t.Helper()
	m, _, _ := newTestMonitors(t)
	return Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Updates: u})
}

func TestSettingsMenu(t *testing.T) {
	newer := update.Release{Version: "v0.1.1", URL: "https://github.com/aL3xyy/crayonkat/releases/tag/v0.1.1"}
	checked := time.Now().Add(-3 * time.Minute)
	tests := []struct {
		name     string
		updates  Updates
		want     []string
		dontWant []string
	}{
		{name: "newer one out", updates: &fakeUpdates{status: update.Status{On: true, Found: newer, Checked: checked}},
			want: []string{"0.1.1 Beta is available", `href="https://github.com/aL3xyy/crayonkat/releases/tag/v0.1.1"`,
				`aria-checked="true"`, "Check now", `data-version="v0.1.1"`, `class="gear-dot"`}},
		{name: "up to date", updates: &fakeUpdates{status: update.Status{On: true, Checked: checked}},
			want: []string{"Up to date · checked 3m ago", `aria-checked="true"`}, dontWant: []string{" is available", "<dialog", `class="gear-dot"`}},
		{name: "turned off", updates: &fakeUpdates{status: update.Status{}},
			want: []string{`aria-checked="false"`, "Off · You can still check now", "Check now"}},
		{name: "no internet", updates: &fakeUpdates{status: update.Status{On: true, Checked: checked, Err: fmt.Errorf("dial tcp: no such host")}},
			want: []string{"Couldn&#39;t check · 3m ago"}, dontWant: []string{"no such host"}},
		// A fake list is worth saying out loud, not just "couldn't check".
		{name: "bad signature", updates: &fakeUpdates{status: update.Status{On: true, Checked: checked, Err: fmt.Errorf("check: %w", update.ErrSignature)}},
			want: []string{"The update couldn&#39;t be verified"}},
		// A build between tags never looks, so there's nothing to switch.
		{name: "not a release", updates: nil,
			want: []string{"This version doesn't check for updates"}, dontWant: []string{"Check now", `action="/admin/updates"`, "<dialog"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := do(updateServer(t, tt.updates), "GET", "/admin", nil).Body.String()
			for _, w := range tt.want {
				if !strings.Contains(body, w) {
					t.Errorf("dashboard is missing %q", w)
				}
			}
			for _, w := range tt.dontWant {
				if strings.Contains(body, w) {
					t.Errorf("dashboard shows %q", w)
				}
			}
		})
	}
}

// The settings are on every page, and come back to the page they were used on.
func TestSettingsOnEveryPage(t *testing.T) {
	h := settingsServer(t)
	for _, path := range []string{"/", "/m/shop%20one", "/admin", "/admin/new", "/admin/alerts"} {
		rec := do(h, "GET", path, nil)
		body := rec.Body.String()
		if !strings.Contains(body, `id="settings"`) || !strings.Contains(body, "0.1.1 Beta is available") {
			t.Errorf("%s has no settings menu", path)
		}
		if !strings.Contains(body, `name="back" value="`+path+`"`) {
			t.Errorf("%s doesn't come back to itself", path)
		}
		// A page with buttons must not be shown inside another website.
		if rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s can be framed", path)
		}
	}
}

// Strangers can see the status page: no settings, no menu with links they'd
// only get a 403 from, and no version, which tells them which bugs to try.
func TestSettingsNotForStrangers(t *testing.T) {
	stranger := map[string]func(*http.Request){
		"through a tunnel":     func(r *http.Request) { r.Header.Set("Cf-Connecting-Ip", "203.0.113.9") },
		"from another machine": func(r *http.Request) { r.RemoteAddr = "192.168.1.30:5555" },
		"under another name":   func(r *http.Request) { r.Host = "evil.example" },
	}
	h := settingsServer(t)
	for name, change := range stranger {
		for _, path := range []string{"/", "/m/shop%20one"} {
			r := httptest.NewRequest("GET", path, nil)
			r.Host, r.RemoteAddr = "127.0.0.1:8080", "127.0.0.1:5555"
			change(r)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			body := rec.Body.String()
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d", path, name, rec.Code)
			}
			if strings.Contains(body, "0.1.") || strings.Contains(body, `id="settings"`) {
				t.Errorf("%s %s shows the settings or a version", path, name)
			}
			if strings.Contains(body, `href="/admin`) {
				t.Errorf("%s %s links to the dashboard", path, name)
			}
		}
	}
}

func settingsServer(t *testing.T) http.Handler {
	t.Helper()
	m, _, _ := newTestMonitors(t)
	found := update.Release{Version: "v0.1.1", URL: "https://example.com"}
	store := NewStore([]scheduler.Monitor{{Name: "shop one", Target: "https://example.com", Interval: time.Minute}})
	return Handler(store, Options{Monitors: m, Alerts: newTestControl(t, ""), Version: "v0.1.0",
		Updates: &fakeUpdates{status: update.Status{On: true, Found: found}}})
}

// The version is in the settings on every page, also in a build that never
// looks for updates.
func TestVersionInSettings(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	for name, u := range map[string]Updates{"release": &fakeUpdates{}, "between tags": nil} {
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Version: "v1.2.3", Updates: u})
		for _, path := range []string{"/", "/admin", "/admin/alerts"} {
			body := do(h, "GET", path, nil).Body.String()
			if !strings.Contains(body, `<span class="set-version">1.2.3</span>`) {
				t.Errorf("%s: %s doesn't show the version in the settings", name, path)
			}
		}
	}
}

func TestWhatsNew(t *testing.T) {
	found := update.Release{Version: "v0.2.1", URL: "https://example.com", Notes: []string{"A gear on every page", "<b>Faster</b>"}}
	u := &fakeUpdates{status: update.Status{On: true, Found: found}}
	body := do(updateServer(t, u), "GET", "/admin", nil).Body.String()
	for _, want := range []string{"What's new", "<li>A gear on every page</li>", "<li>&lt;b&gt;Faster&lt;/b&gt;</li>"} {
		if !strings.Contains(body, want) {
			t.Errorf("the popup is missing %q", want)
		}
	}
	u.status.Found.Notes = nil // Releases before v0.2.1 have none.
	if body := do(updateServer(t, u), "GET", "/admin", nil).Body.String(); strings.Contains(body, `class="news"`) {
		t.Error("an empty list is shown")
	}
}

func TestReleaseNotes(t *testing.T) {
	const log = "## v1.1.0\n- Added <b>tags</b>\n\n## v1.0.1\n- Fixed the gear\n\n## v1.0.0\n- Added a gear\n\n## v0.9.0\n- Tried a beta\n"
	page := func(version, log string) string {
		_, m := adminServer(t)
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Version: version, Changelog: log})
		return do(h, "GET", "/admin", nil).Body.String()
	}
	for version, open := range map[string]string{
		"v1.0.1": "v1.0.1", // The one that runs.
		"v1.1.1-0.20261223135615-95fa8d914964+dirty": "v1.1.0", // A build after it: the newest.
	} {
		body := page(version, log)
		if n := strings.Count(body, `<details class="fold" data-notes`); n != 3 {
			t.Errorf("%s: %d versions, want 3", version, n)
		}
		if strings.Count(body, `<details class="fold" data-notes open`) != 1 || !strings.Contains(body, `<details class="fold" data-notes open><summary><b>`+update.Label(open)) {
			t.Errorf("%s: %s isn't the one that's open", version, open)
		}
		if got := strings.Contains(body, "Your version</span></summary>"); got != (version == open) {
			t.Errorf("%s: marked as yours = %v", version, got)
		}
		if strings.Contains(body, "Tried a beta") {
			t.Errorf("%s: a version from before v1 is in the list", version)
		}
		if strings.Contains(body, "<b>tags") || strings.Index(body, "Fixed the gear") > strings.Index(body, "Added a gear") {
			t.Errorf("%s: a tag got through, or the order is wrong", version)
		}
		if got := strings.Contains(body, "When Windows asks for permission"); got != (runtime.GOOS == "windows") {
			t.Errorf("advice about Windows = %v on %s", got, runtime.GOOS)
		}
	}
	// Before v1 there's nothing to list.
	if strings.Contains(page("v0.9.0", "## v0.9.0\n- Tried a beta\n"), `value="notes"`) {
		t.Error("an empty section")
	}
}

func TestUpdateSwitch(t *testing.T) {
	u := &fakeUpdates{status: update.Status{On: true}}
	h := updateServer(t, u)

	rec := do(h, "POST", "/admin/updates", url.Values{"on": {"0"}, "back": {"/admin/alerts"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/alerts" {
		t.Fatalf("off = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if u.status.On {
		t.Error("still on")
	}
	do(h, "POST", "/admin/updates", url.Values{"on": {"1"}})
	if !u.status.On {
		t.Error("still off")
	}
	// Without a watcher there's no switch to flip.
	if rec := do(updateServer(t, nil), "POST", "/admin/updates", url.Values{"on": {"1"}}); rec.Code != http.StatusNotFound {
		t.Errorf("no watcher = %d, want 404", rec.Code)
	}
}

type fakeInstall struct {
	now    update.Progress
	starts int
	err    error
}

func (f *fakeInstall) Start() error              { f.starts++; return f.err }
func (f *fakeInstall) Progress() update.Progress { return f.now }

func installServer(t *testing.T, in Install) http.Handler {
	t.Helper()
	m, _, _ := newTestMonitors(t)
	found := update.Release{Version: "v0.2.0", URL: "https://github.com/x", File: update.File{Name: "CrayonKat.exe"}}
	return Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""),
		Updates: &fakeUpdates{status: update.Status{On: true, Found: found, Checked: time.Now()}}, Install: in})
}

func TestInstallButton(t *testing.T) {
	const button, busy, instead = `action="/admin/updates/install"`, "data-installing>", "Download it instead"
	failed := func(version string, err error) *fakeInstall {
		return &fakeInstall{now: update.Progress{State: update.Failed, Version: version, Err: err}}
	}
	tests := []struct {
		name     string
		install  Install
		want     []string
		dontWant []string
	}{
		{name: "ready to install", install: &fakeInstall{},
			want: []string{button, "0.2.0 Beta is available", "CrayonKat installs it and reopens"}, dontWant: []string{busy, instead, ">Download<"}},
		{name: "can't install here", install: nil,
			want: []string{">Download<"}, dontWant: []string{button}},
		{name: "downloading", install: &fakeInstall{now: update.Progress{State: update.Downloading, Version: "v0.2.0", Percent: 40}},
			want: []string{busy, "Downloading 0.2.0 Beta… 40%", "disabled>Install"}, dontWant: []string{instead}},
		{name: "went back", install: failed("v0.2.0", update.ErrWentBack),
			want: []string{button, "0.2.0 Beta didn&#39;t start, so CrayonKat went back to your previous version", instead}, dontWant: []string{busy}},
		{name: "wrong file", install: failed("v0.2.0", fmt.Errorf("x: %w", update.ErrWrongFile)),
			want: []string{"didn&#39;t match the released file, so it was deleted", instead}},
		{name: "not allowed", install: failed("v0.2.0", &fs.PathError{Op: "open", Path: "secret", Err: fs.ErrPermission}),
			want: []string{"doesn&#39;t have permission to change its own folder", instead}, dontWant: []string{"secret"}},
		{name: "something else", install: failed("v0.2.0", errors.New("dial tcp: oh no")),
			want: []string{"0.2.0 Beta couldn&#39;t be installed", instead}, dontWant: []string{"oh no"}},
		// v0.1.9 not starting says nothing about v0.2.0.
		{name: "an older one went back", install: failed("v0.1.9", update.ErrWentBack),
			want: []string{button, "0.2.0 Beta is available"}, dontWant: []string{"0.1.9", instead}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := do(installServer(t, tt.install), "GET", "/admin", nil).Body.String()
			for _, w := range tt.want {
				if !strings.Contains(body, w) {
					t.Errorf("dashboard is missing %q", w)
				}
			}
			for _, w := range tt.dontWant {
				if strings.Contains(body, w) {
					t.Errorf("dashboard shows %q", w)
				}
			}
		})
	}
}

func TestInstallRequests(t *testing.T) {
	in := &fakeInstall{now: update.Progress{State: update.Downloading, Version: "v0.2.0", Percent: 7}}
	h := installServer(t, in)
	rec := do(h, "POST", "/admin/updates/install", url.Values{"back": {"/admin/alerts"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/alerts" || in.starts != 1 {
		t.Errorf("install = %d to %q, started %d times", rec.Code, rec.Header().Get("Location"), in.starts)
	}
	rec = do(h, "GET", "/admin/updates/install", nil)
	if got, want := strings.TrimSpace(rec.Body.String()), `{"state":"downloading","said":"Downloading 0.2.0 Beta… 7%"}`; got != want {
		t.Errorf("progress = %s, want %s", got, want)
	}
	in.err = errors.New("no new version to install")
	if rec := do(h, "POST", "/admin/updates/install", nil); rec.Code != http.StatusConflict {
		t.Errorf("nothing to install = %d, want 409", rec.Code)
	}
	none := installServer(t, nil)
	for _, method := range []string{"GET", "POST"} {
		if rec := do(none, method, "/admin/updates/install", nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s where it can't install = %d, want 404", method, rec.Code)
		}
	}
}

func TestCheckNow(t *testing.T) {
	u := &fakeUpdates{}
	h := updateServer(t, u)
	rec := do(h, "POST", "/admin/updates/check", url.Values{"back": {"/admin/new"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/new" {
		t.Fatalf("check = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if u.checks != 1 {
		t.Errorf("looked %d times, want 1", u.checks)
	}
	// A failed look still goes back: the menu says what went wrong.
	u.status.Err = fmt.Errorf("no internet")
	if rec := do(h, "POST", "/admin/updates/check", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("failed look = %d, want 303", rec.Code)
	}
	if rec := do(updateServer(t, nil), "POST", "/admin/updates/check", nil); rec.Code != http.StatusNotFound {
		t.Errorf("no watcher = %d, want 404", rec.Code)
	}
}

// Back only ever goes to a page here, never to another site.
func TestBackStaysHere(t *testing.T) {
	h := updateServer(t, &fakeUpdates{})
	for back, want := range map[string]string{
		"/admin/alerts":        "/admin/alerts",
		"/admin":               "/admin",
		"":                     "/admin",
		"https://evil.example": "/admin",
		"//evil.example":       "/admin",
		"/administrator":       "/admin",
		"/":                    "/",
		"/m/shop":              "/m/shop",
		"/somewhere":           "/admin",
	} {
		rec := do(h, "POST", "/admin/updates/check", url.Values{"back": {back}})
		if got := rec.Header().Get("Location"); got != want {
			t.Errorf("back %q went to %q, want %q", back, got, want)
		}
	}
}
