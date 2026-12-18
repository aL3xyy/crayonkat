package probe

import (
	"context"
	"crypto/tls"
	"net"
	"time"
)

// CertWarnBefore is how close to expiry a cert can get before it counts as
// DEGRADED. Exported so the status page colours the cert line by the same rule.
const CertWarnBefore = 14 * 24 * time.Hour

// fromCert works out what a cert's expiry date means for the site, as of now.
func fromCert(expiry, now time.Time) (Status, Reason) {
	if expiry.Sub(now) <= CertWarnBefore {
		return StatusDegraded, ReasonCertExpiring
	}
	return StatusUp, ""
}

// CheckTLS does a TLS handshake with addr (host:port) and checks when its cert expires.
// The dialer decides which certs to trust. Timeouts are up to the caller, through ctx.
func CheckTLS(ctx context.Context, dialer *tls.Dialer, addr string) Result {
	target := "tls://" + addr
	if _, _, err := net.SplitHostPort(addr); err != nil {
		// No usable host:port, so nothing was contacted.
		return Result{Target: target, Status: StatusUnknown, Err: err}
	}
	start := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	latency := time.Since(start)
	if err != nil {
		// An invalid or expired cert fails right here, in the handshake.
		status, reason := fromError(err)
		return Result{Target: target, Status: status, Reason: reason, Latency: latency, Err: err}
	}
	defer conn.Close()

	// The first cert is the server's own, the rest are the chain up to the CA.
	expiry := conn.(*tls.Conn).ConnectionState().PeerCertificates[0].NotAfter
	status, reason := fromCert(expiry, time.Now())
	return Result{Target: target, Status: status, Reason: reason, Latency: latency, CertExpiry: expiry}
}
