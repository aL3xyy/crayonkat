package status

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

func TestLatencyRange(t *testing.T) {
	ms := time.Millisecond
	tests := []struct {
		name           string
		checks         []Check
		wantLo, wantHi time.Duration
		wantOK         bool
	}{
		{"none", nil, 0, 0, false},
		// Give-up times of DOWN checks aren't response times.
		{"down left out", []Check{lat(up, 120), lat(down, 15000), lat(degraded, 10500), lat(up, 80)}, 80 * ms, 10500 * ms, true},
		{"only down", []Check{lat(down, 15000)}, 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lo, hi, ok := latencyRange(tt.checks)
			if lo != tt.wantLo || hi != tt.wantHi || ok != tt.wantOK {
				t.Errorf("latencyRange() = %v, %v, %v; want %v, %v, %v", lo, hi, ok, tt.wantLo, tt.wantHi, tt.wantOK)
			}
		})
	}
}

func TestAddressFor(t *testing.T) {
	tests := []struct {
		name             string
		target           string
		showLinks, local bool
		want             string
	}{
		// Someone at the machine itself may see everything.
		{"local sees tcp", "tcp://db.internal:5432", false, true, "tcp://db.internal:5432"},
		{"remote never sees tcp", "tcp://db.internal:5432", true, false, ""},
		{"remote, links off", "https://shop.example", false, false, ""},
		// Same rule as the link: no password or token for remote viewers.
		{"remote, links on", "https://u:p@shop.example/?t=1", true, false, "https://shop.example/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := addressFor(tt.target, tt.showLinks, tt.local); got != tt.want {
				t.Errorf("addressFor() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRecentChecks(t *testing.T) {
	cs := timed(up, down)
	cs[0].StatusCode, cs[0].Latency = 200, 212*time.Millisecond
	cs[1].Reason, cs[1].Latency = probe.ReasonTimeout, 15*time.Second
	got := recentChecks(cs, "HTTPS", sinceBase)
	// Newest first, the way people read a log.
	want := []recentCheck{
		{Time: "14:00:30", State: "down", Word: "Down", Response: "No response", Took: "15.0 s", What: "There was no answer in time."},
		{Time: "14:00:00", State: "up", Word: "Up", Response: "200 OK", Took: "212 ms"},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("recentChecks() = %+v\nwant %+v", got, want)
	}

	if got := recentChecks(cs, "HTTPS", sinceBase.AddDate(0, 0, 1))[0].Time; got != "18 Dec 14:00:30" {
		t.Errorf("time a day later = %q, want the date too", got)
	}

	many := make([]Check, HistorySize)
	if n := len(recentChecks(many, "TCP", sinceBase)); n != recentRows {
		t.Errorf("rows = %d, want the newest %d", n, recentRows)
	}
}

func TestDetailPage(t *testing.T) {
	ms := []scheduler.Monitor{
		{Name: "db / main", Target: "tcp://db.internal:5432", Interval: 30 * time.Second},
	}
	s := NewStore(ms)
	s.Record("db / main", probe.Result{Status: probe.StatusDown, Reason: probe.ReasonRefused}, time.Now())

	tests := []struct {
		name     string
		opts     Options
		host     string
		path     string
		wantCode int
		want     []string
		never    []string
	}{
		{"public view", Options{}, "status.example", "/m/db%20%2F%20main", http.StatusOK,
			[]string{"db / main", "The connection was refused", "Recent checks"}, []string{"db.internal", `href="/admin`}},
		// At the machine with the dashboard on: the address and an Edit link.
		{"local view", Options{Monitors: NewMonitors("", ms, nil)}, "127.0.0.1:8080", "/m/db%20%2F%20main", http.StatusOK,
			[]string{"tcp://db.internal:5432", `href="/admin/monitors/db%20%2F%20main/edit"`}, nil},
		{"unknown", Options{}, "status.example", "/m/nope", http.StatusNotFound, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", tt.path, nil)
			r.Host, r.RemoteAddr = tt.host, "127.0.0.1:50000"
			rec := httptest.NewRecorder()
			Handler(s, tt.opts).ServeHTTP(rec, r)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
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

	// The status page links each row to its details page.
	rec := httptest.NewRecorder()
	Handler(s, Options{}).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(rec.Body.String(), `href="/m/db%20%2F%20main"`) {
		t.Error("status page has no link to the details page")
	}
}

// In a flood of visitors, a page waits its turn and then comes without the
// history, instead of starting one more read.
func TestHistoryReadsAreLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := longReader{busy: make(chan struct{}, maxLongReads)}
		for range maxLongReads {
			l.busy <- struct{}{}
		}
		start := time.Now()
		// There's no database, so a read that starts anyway panics.
		_, err := l.read(t.Context(), MonitorStatus{}, start)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != longReadLimit {
			t.Errorf("read = %v after %s, want it to give up after %s", err, time.Since(start), longReadLimit)
		}
	})
}

// Every page gives its place back, or the history would disappear for good
// after a few visitors.
func TestHistoryReadsGiveTheirPlaceBack(t *testing.T) {
	db, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := Handler(NewStore([]scheduler.Monitor{mon("blog")}), Options{History: db})
	for i := range maxLongReads + 1 {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, "GET", "/m/blog", nil))
		if ctx.Err() != nil {
			t.Fatalf("page %d had to wait", i+1)
		}
		cancel()
	}
}
