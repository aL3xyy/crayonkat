package status

import (
	"errors"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/online"
	"github.com/aL3xyy/crayonkat/internal/words"
)

// fakeInternet stands in for online.Checker.
type fakeInternet struct{ status online.Status }

func (f *fakeInternet) Status() online.Status { return f.status }
func (f *fakeInternet) SetOn(on bool) error {
	f.status.On = on
	if !on {
		f.status.Offline = false
	}
	return nil
}

func internetServer(t *testing.T, i Internet) http.Handler {
	t.Helper()
	m, _, _ := newTestMonitors(t)
	return Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Internet: i})
}

func TestInternetSwitchInMenu(t *testing.T) {
	tests := []struct {
		name     string
		internet Internet
		want     []string
		dontWant []string
	}{
		{name: "on", internet: &fakeInternet{status: online.Status{On: true}},
			want: []string{"Internet check", `action="/admin/internet"`, `aria-label="Internet check" name="on" value="0"`}},
		{name: "off", internet: &fakeInternet{},
			want: []string{`aria-label="Internet check" name="on" value="1"`}},
		// No hosts to test (-internet-hosts ""): nothing to switch.
		{name: "no hosts", internet: nil, dontWant: []string{"Internet check"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := do(internetServer(t, tt.internet), "GET", "/admin", nil).Body.String()
			for _, w := range tt.want {
				if !strings.Contains(body, w) {
					t.Errorf("menu is missing %q", w)
				}
			}
			for _, w := range tt.dontWant {
				if strings.Contains(body, w) {
					t.Errorf("menu shows %q", w)
				}
			}
		})
	}
}

func TestInternetSwitch(t *testing.T) {
	i := &fakeInternet{status: online.Status{On: true}}
	h := internetServer(t, i)
	rec := do(h, "POST", "/admin/internet", url.Values{"on": {"0"}, "back": {"/admin/alerts"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/alerts" {
		t.Fatalf("off = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if i.status.On {
		t.Error("still on")
	}
	do(h, "POST", "/admin/internet", url.Values{"on": {"1"}})
	if !i.status.On {
		t.Error("still off")
	}
	if rec := do(internetServer(t, nil), "POST", "/admin/internet", url.Values{"on": {"1"}}); rec.Code != http.StatusNotFound {
		t.Errorf("no checker = %d, want 404", rec.Code)
	}
}

// The dashboard says why everything turned grey. The public status page
// doesn't: that's about this machine, not the sites.
func TestOfflineLine(t *testing.T) {
	since := time.Now().Add(-5 * time.Minute)
	off := &fakeInternet{status: online.Status{On: true, Offline: true, Since: since}}
	body := do(internetServer(t, off), "GET", "/admin", nil).Body.String()
	if want := "CrayonKat hasn't reached the internet since " + words.Clock(since, time.Now(), "15:04"); !strings.Contains(body, want) {
		t.Errorf("dashboard is missing %q", want)
	}
	if body := do(internetServer(t, off), "GET", "/", nil).Body.String(); strings.Contains(body, "reached the internet since") {
		t.Error("the status page shows the offline line")
	}
	on := &fakeInternet{status: online.Status{On: true}}
	if body := do(internetServer(t, on), "GET", "/admin", nil).Body.String(); strings.Contains(body, "reached the internet since") {
		t.Error("online, but the dashboard shows the offline line")
	}
}

type fakeSaving struct {
	since time.Time
	err   error
}

func (f fakeSaving) Trouble() (time.Time, error) { return f.since, f.err }

func TestUnsavedLine(t *testing.T) {
	const line = "history hasn&#39;t been saved since"
	file := filepath.Join(t.TempDir(), "damaged.db")
	if err := os.WriteFile(file, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, damaged := history.Open(t.Context(), file)
	db, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "crayonkat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	since := time.Now().Add(-5 * time.Minute)
	tests := []struct {
		name          string
		saving        fakeSaving
		want, wantNot string
	}{
		{"fine", fakeSaving{}, "", line},
		{"disk full", fakeSaving{since, errors.New("disk full")}, "enough free space", "is damaged"},
		{"damaged", fakeSaving{since, damaged}, "crayonkat.db is damaged", "enough free space"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewMonitors("", nil, nil)
			h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), History: db, Saving: tt.saving})
			body := html.UnescapeString(do(h, "GET", "/admin", nil).Body.String())
			if tt.want != "" && (!strings.Contains(body, tt.want) || !strings.Contains(body, html.UnescapeString(line))) {
				t.Errorf("missing %q", tt.want)
			}
			if strings.Contains(body, html.UnescapeString(tt.wantNot)) {
				t.Errorf("shows %q", tt.wantNot)
			}
			if body := visit(h, "/", "").Body.String(); strings.Contains(body, "been saved since") {
				t.Error("strangers can see it")
			}
		})
	}
}
