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

	status, reason := fromStatusCode(resp.StatusCode)
	return Result{URL: url, Status: status, Reason: reason, StatusCode: resp.StatusCode, Latency: latency}
}

// fromStatusCode works out what a status code means for the site.
func fromStatusCode(code int) (Status, Reason) {
	switch {
	case code >= 200 && code < 400:
		return StatusUp, ""
	case code == http.StatusTooManyRequests:
		// The server is alive, it just won't answer the probe right now.
		return StatusUnknown, ReasonRateLimited
	default:
		return StatusDown, ReasonHTTPStatus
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
