package status

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

func TestHandler(t *testing.T) {
	s := NewStore([]string{"blog", "shop"})
	s.Record("shop", probe.Result{Target: "tcp://db.internal:5432", Status: probe.StatusDown, Reason: probe.ReasonRefused}, time.Now())
	h := Handler(s)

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
	for _, want := range []string{"blog", "shop", "DOWN", "REFUSED", "1 down"} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	// Targets can be internal hosts, and the page may be public.
	if strings.Contains(body, "db.internal") {
		t.Error("page shows a target")
	}
}
