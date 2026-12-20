package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
)

// userAgent names the probe in every request. Some firewalls block Go's default
// one, and the link tells site owners what's checking them.
const userAgent = "CrayonKat/0.1 (+https://github.com/aL3xyy/crayonkat)"

// Expect is what a web page has to answer with to count as UP. The zero value
// takes any good answer.
type Expect struct {
	Status int    // The exact status code, 0 for any below 400.
	Text   string // Has to be somewhere in the page, empty for no check.
}

// Check does a single GET to url and tells you how it went.
// Timeouts are up to the caller, through ctx and the client.
func Check(ctx context.Context, client *http.Client, url string, want Expect) Result {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		// The URL itself is broken, so the site was never contacted.
		return Result{Target: url, Status: StatusUnknown, Err: err}
	}
	req.Header.Set("User-Agent", userAgent)

	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start)
	if err != nil {
		status, reason := fromError(err)
		return Result{Target: url, Status: status, Reason: reason, Latency: latency, Err: err}
	}
	defer resp.Body.Close()

	// resp.Request is the last request in the redirect chain, so its host is where things ended up.
	leftSite := !sameSite(req.URL.Hostname(), resp.Request.URL.Hostname())
	status, reason := fromResponse(resp.StatusCode, latency, leftSite, want.Status)
	if want.Text != "" && (status == StatusUp || status == StatusDegraded) {
		found, readErr := contains(resp.Body, want.Text)
		switch {
		case readErr != nil:
			// The connection broke halfway through the page.
			status, reason = fromError(readErr)
			latency, err = time.Since(start), readErr
		case !found:
			status, reason = StatusDown, ReasonTextMissing
		}
	}
	// An HTTPS answer already carries the site's certificate, so its expiry
	// comes for free, no second connection needed. Plain HTTP has none, and
	// after a redirect to another site it's the wrong site's.
	var expiry time.Time
	if !leftSite && resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		expiry = resp.TLS.PeerCertificates[0].NotAfter
	}
	status, reason = certStatus(status, reason, expiry, time.Now())
	return Result{Target: url, Status: status, Reason: reason, StatusCode: resp.StatusCode, Latency: latency, Err: err, CertExpiry: expiry}
}

const (
	// How far into a page the text is searched. Some answers never end.
	maxSearch = 1 << 20
	// How much of it is in memory at a time. A hundred checks can run at once.
	searchStep = 32 << 10
)

// contains reports whether text is in the first maxSearch bytes of r. It stops
// reading once it's found.
func contains(r io.Reader, text string) (bool, error) {
	r = io.LimitReader(r, maxSearch)
	want := []byte(text)
	buf := make([]byte, 0, searchStep+len(want))
	for {
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if bytes.Contains(buf, want) {
			return true, nil
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		// The text can start at the end of this piece and go on in the next.
		if keep := len(want) - 1; len(buf) > keep {
			buf = buf[:copy(buf, buf[len(buf)-keep:])]
		}
	}
}

// certStatus applies the TLS check's expiry rule to an HTTPS answer, so an
// expiring certificate shows the same way whichever check found it. Only an
// UP result is changed: slow or down already says more than the certificate.
func certStatus(status Status, reason Reason, expiry, now time.Time) (Status, Reason) {
	if status != StatusUp || expiry.IsZero() {
		return status, reason
	}
	return fromCert(expiry, now)
}

// slowAfter is how long a good response can take before it counts as DEGRADED.
const slowAfter = 10 * time.Second

// fromResponse works out what a response means for the site: its status code,
// how long it took, and whether redirects left the site. want is the only good
// code, or 0.
func fromResponse(code int, latency time.Duration, leftSite bool, want int) (Status, Reason) {
	switch {
	case leftSite:
		// Whatever answered isn't the monitored site, so its status code means nothing.
		return StatusDown, ReasonUnexpectedRedirect
	case want != 0 && code == want:
		// Whatever it means for other sites, it's right for this one.
	case code == http.StatusTooManyRequests:
		// The server is alive, it just won't answer the probe right now.
		return StatusUnknown, ReasonRateLimited
	case code < 200 || code >= 400:
		return StatusDown, ReasonHTTPStatus
	case want != 0:
		return StatusDown, ReasonWrongStatus
	}
	if latency >= slowAfter {
		return StatusDegraded, ReasonSlow
	}
	return StatusUp, ""
}

// fromError works out what a failed check means for the site.
func fromError(err error) (Status, Reason) {
	if errors.Is(err, context.Canceled) {
		// The probe was stopped, so nothing was learned about the target.
		return StatusUnknown, ReasonCanceled
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return StatusDown, ReasonTimeout
	}
	if errors.Is(err, errRefused) {
		return StatusDown, ReasonRefused
	}
	if errors.Is(err, errReset) {
		return StatusDown, ReasonReset
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return StatusDown, ReasonDNS
	}
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		return StatusDown, ReasonTLS
	}
	return StatusDown, ReasonOther
}

// sameSite reports whether two hosts belong to the same site, e.g.
// example.com and www.example.com.
func sameSite(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	// IPs have no domain to share, so only an exact match counts.
	if net.ParseIP(a) != nil || net.ParseIP(b) != nil {
		return false
	}
	siteA, errA := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(a))
	siteB, errB := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(b))
	return errA == nil && errB == nil && siteA == siteB
}
