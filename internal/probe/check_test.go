package probe

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestCheck covers the cases where the server does answer,
// so all we care about is the status code.
func TestCheck(t *testing.T) {
	tests := []struct {
		name       string
		code       int    // status the fake server sends back
		wantStatus Status // what we expect Check to say
	}{
		{name: "200 is up", code: http.StatusOK, wantStatus: StatusUp},
		{name: "500 is down", code: http.StatusInternalServerError, wantStatus: StatusDown},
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
		})
	}
}

// TestCheckFailures covers the cases where nothing comes back at all,
// and checks that we can tell why.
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
				return &http.Client{}, "http://does-not-exist.invalid"
			},
			wantReason: ReasonDNS,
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
