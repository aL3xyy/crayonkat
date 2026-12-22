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
		// No scheme: rejected up front instead of being tried as HTTP and
		// coming back DOWN.
		{"no scheme", "example.com", StatusUnknown, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := CheckTarget(t.Context(), srv.Client(), tt.target, Expect{})
			if res.Status != tt.wantStatus || res.Reason != tt.wantReason {
				t.Errorf("CheckTarget(%q) = %s %s, want %s %s", tt.target, res.Status, res.Reason, tt.wantStatus, tt.wantReason)
			}
		})
	}
}

func TestValidateTarget(t *testing.T) {
	tests := []struct {
		target  string
		wantErr bool
	}{
		{"https://example.com", false},
		{"http://example.com:8080/health", false},
		{"tcp://example.com:443", false},
		{"tls://example.com:443", false},
		{"dns://example.com", false},
		{"game://cs2-bom2", false},
		// These would all pass startup and then come back DOWN, which looks
		// like a real outage instead of a typo in the file.
		{"example.com", true},           // no scheme
		{"TCP://example.com:443", true}, // schemes are lowercase
		{"ftp://example.com", true},
		{"https://", true},
		{"tcp://example.com", true},       // no port
		{"tcp://:443", true},              // no host
		{"tls://example.com:https", true}, // port must be a number
		{"tcp://example.com:70000", true},
		{"dns://", true},
		{"dns://1.2.3.4", true},        // an IP has nothing to resolve
		{"dns://example.com/", true},   // a path isn't part of a hostname
		{"dns://example.com:53", true}, // dns:// takes a name, not a server
		{"https://example.com:0", true},
		{"game://", true},
		{"game://1.2.3.4", true}, // only servers from the list
		{"game://cs2-bom2/", true},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			err := ValidateTarget(tt.target)
			if gotErr := err != nil; gotErr != tt.wantErr {
				t.Errorf("ValidateTarget(%q) error = %v, want error: %t", tt.target, err, tt.wantErr)
			}
		})
	}
}
