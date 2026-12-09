package probe

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestFromCert checks when a certificate counts as expiring soon, no real cert needed.
func TestFromCert(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		left       time.Duration // how long until cert expires
		wantStatus Status
		wantReason Reason
	}{
		{name: "30 days left is up", left: 30 * day, wantStatus: StatusUp},
		{name: "just over 14 days is up", left: 14*day + time.Minute, wantStatus: StatusUp},
		{name: "14 days left is expiring", left: 14 * day, wantStatus: StatusDegraded, wantReason: ReasonCertExpiring},
		{name: "1 day left is expiring", left: day, wantStatus: StatusDegraded, wantReason: ReasonCertExpiring},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotStatus, gotReason := fromCert(now.Add(tt.left), now)
			if gotStatus != tt.wantStatus || gotReason != tt.wantReason {
				t.Errorf("fromCert(now+%v) = %s, %q, want %s, %q", tt.left, gotStatus, gotReason, tt.wantStatus, tt.wantReason)
			}
		})
	}
}

// TestCheckTLS runs real handshakes against a local test server.
func TestCheckTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()

	// The test server's cert is self-signed, so trust it explicitly,
	// the way a browser trusts a real certificate authority.
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	trusted := &tls.Dialer{Config: &tls.Config{RootCAs: pool}}

	tests := []struct {
		name       string
		dialer     *tls.Dialer
		addr       string
		wantStatus Status
		wantReason Reason
		wantExpiry time.Time // zero when no cert should be read
	}{
		{name: "trusted cert is up", dialer: trusted, addr: addr, wantStatus: StatusUp, wantExpiry: srv.Certificate().NotAfter},
		{name: "untrusted cert is a tls failure", dialer: &tls.Dialer{}, addr: addr, wantStatus: StatusDown, wantReason: ReasonTLS},
		{name: "missing port is unknown", dialer: trusted, addr: "127.0.0.1", wantStatus: StatusUnknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CheckTLS(t.Context(), tt.dialer, tt.addr)
			if got.Status != tt.wantStatus || got.Reason != tt.wantReason {
				t.Errorf("CheckTLS(%q) = %s %q, want %s %q", tt.addr, got.Status, got.Reason, tt.wantStatus, tt.wantReason)
			}
			if !got.CertExpiry.Equal(tt.wantExpiry) {
				t.Errorf("CertExpiry = %v, want %v", got.CertExpiry, tt.wantExpiry)
			}
		})
	}
}
