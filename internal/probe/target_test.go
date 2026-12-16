package probe

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestCheckTarget only checks that each scheme reaches the right kind of check.
// The checks themselves have their own tests.
func TestCheckTarget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(srv.Close)
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(tlsSrv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	tlsHost := strings.TrimPrefix(tlsSrv.URL, "https://")

	tests := []struct {
		name       string
		target     string
		wantStatus Status
		wantReason Reason
	}{
		{"http", srv.URL, StatusUp, ""},
		{"tcp", "tcp://" + host, StatusUp, ""},
		{"dns", "dns://nothing.invalid", StatusDown, ReasonDNS},
		// The test server's cert isn't trusted by the system, so reaching
		// the TLS check shows up as DOWN / TLS.
		{"tls", "tls://" + tlsHost, StatusDown, ReasonTLS},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := CheckTarget(t.Context(), srv.Client(), tt.target)
			if res.Status != tt.wantStatus || res.Reason != tt.wantReason {
				t.Errorf("CheckTarget(%q) = %s %s, want %s %s", tt.target, res.Status, res.Reason, tt.wantStatus, tt.wantReason)
			}
		})
	}
}
