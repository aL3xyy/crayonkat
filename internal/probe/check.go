package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"time"
)

// Check does a single GET to url and tells you how it went.
// Timeouts are up to the caller, through ctx and the client.
func Check(ctx context.Context, client *http.Client, url string) Result {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		// The URL itself is broken, so the site was never contacted.
		return Result{URL: url, Status: StatusUnknown, Err: err}
	}

	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start)
	if err != nil {
		return Result{URL: url, Status: StatusDown, Reason: failureReason(err), Latency: latency, Err: err}
	}
	defer resp.Body.Close()

	status, reason := fromResponse(resp.StatusCode, latency)
	return Result{URL: url, Status: status, Reason: reason, StatusCode: resp.StatusCode, Latency: latency}
}

// slowAfter is how long a good response can take before it counts as DEGRADED.
const slowAfter = 10 * time.Second

// fromResponse works out what a status code and response time mean for the site.
func fromResponse(code int, latency time.Duration) (Status, Reason) {
	switch {
	case code == http.StatusTooManyRequests:
		// The server is alive, it just won't answer the probe right now.
		return StatusUnknown, ReasonRateLimited
	case code < 200 || code >= 400:
		return StatusDown, ReasonHTTPStatus
	case latency >= slowAfter:
		return StatusDegraded, ReasonSlow
	default:
		return StatusUp, ""
	}
}

// failureReason works out why a request got no response.
func failureReason(err error) Reason {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ReasonTimeout
	}
	if isRefused(err) {
		return ReasonRefused
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return ReasonDNS
	}
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		return ReasonTLS
	}
	return ReasonOther
}
