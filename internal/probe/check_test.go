package probe

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// TestCheck covers the cases where the server does answer,
// so only the status code matters.
func TestCheck(t *testing.T) {
	tests := []struct {
		name       string
		code       int    // status the fake server sends back
		wantStatus Status // what Check should report
		wantReason Reason // empty only when up
	}{
		{name: "200 is up", code: http.StatusOK, wantStatus: StatusUp},
		{name: "404 is down", code: http.StatusNotFound, wantStatus: StatusDown, wantReason: ReasonHTTPStatus},
		{name: "500 is down", code: http.StatusInternalServerError, wantStatus: StatusDown, wantReason: ReasonHTTPStatus},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Small local server that just replies with whatever code the row asks for.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.code)
			}))
			defer srv.Close()

			got := Check(t.Context(), srv.Client(), srv.URL)

			if got.Status != tt.wantStatus {
				t.Errorf("status = %s, want %s", got.Status, tt.wantStatus)
			}
			if got.Reason != tt.wantReason {
				t.Errorf("reason = %q, want %q", got.Reason, tt.wantReason)
			}
		})
	}
}

// TestFromStatusCode checks what each status code means for the site,
// no server needed.
func TestFromStatusCode(t *testing.T) {
	tests := []struct {
		code       int
		wantStatus Status
		wantReason Reason
	}{
		{code: 200, wantStatus: StatusUp},
		{code: 399, wantStatus: StatusUp}, // last code that still counts as up
		{code: 400, wantStatus: StatusDown, wantReason: ReasonHTTPStatus},
		{code: 429, wantStatus: StatusUnknown, wantReason: ReasonRateLimited},
		{code: 500, wantStatus: StatusDown, wantReason: ReasonHTTPStatus},
	}

	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.code), func(t *testing.T) {
			gotStatus, gotReason := fromStatusCode(tt.code)
			if gotStatus != tt.wantStatus || gotReason != tt.wantReason {
				t.Errorf("fromStatusCode(%d) = %s, %q, want %s, %q",
					tt.code, gotStatus, gotReason, tt.wantStatus, tt.wantReason)
			}
		})
	}
}

// TestCheckFailures covers the cases where nothing comes back at all,
// and checks that Check reports why.
func TestCheckFailures(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T) (*http.Client, string) // builds the broken case, returns a client and URL to hit
		wantReason Reason
	}{
		{
			name: "slow server times out",
			setup: func(t *testing.T) (*http.Client, string) {
				// The server just hangs until the client gives up.
				// A 50ms timeout keeps the test quick.
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					<-r.Context().Done()
				}))
				t.Cleanup(srv.Close)
				return &http.Client{Timeout: 50 * time.Millisecond}, srv.URL
			},
			wantReason: ReasonTimeout,
		},
		{
			name: "closed port is refused",
			setup: func(t *testing.T) (*http.Client, string) {
				// Start a server only to grab a free port, then close it
				// so nothing's listening there anymore.
				srv := httptest.NewServer(http.NotFoundHandler())
				srv.Close()
				return &http.Client{}, srv.URL
			},
			wantReason: ReasonRefused,
		},
		{
			name: "unknown domain fails dns",
			setup: func(t *testing.T) (*http.Client, string) {
				// .invalid is reserved, so it's guaranteed never to resolve.
				return &http.Client{}, "http://does-not-exist.invalid"
			},
			wantReason: ReasonDNS,
		},
		{
			name: "untrusted cert fails tls",
			setup: func(t *testing.T) (*http.Client, string) {
				// The test server signs its own cert, so a plain client won't trust it.
				srv := httptest.NewTLSServer(http.NotFoundHandler())
				t.Cleanup(srv.Close)
				return &http.Client{}, srv.URL
			},
			wantReason: ReasonTLS,
		},
		{
			name: "server hangs up mid-request is other",
			setup: func(t *testing.T) (*http.Client, string) {
				// Grab the raw connection and close it without sending anything back.
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Errorf("hijack: %v", err)
						return
					}
					conn.Close()
				}))
				t.Cleanup(srv.Close)
				return &http.Client{}, srv.URL
			},
			wantReason: ReasonOther,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, url := tt.setup(t)

			got := Check(t.Context(), client, url)

			if got.Status != StatusDown {
				t.Errorf("status = %s, want %s", got.Status, StatusDown)
			}
			if got.Reason != tt.wantReason {
				t.Errorf("reason = %q, want %q", got.Reason, tt.wantReason)
			}
		})
	}
}
