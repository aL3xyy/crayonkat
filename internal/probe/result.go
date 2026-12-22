// Package probe runs uptime checks and reports the results.
package probe

import "time"

// Status is the outcome of a check.
type Status string

const (
	StatusUp       Status = "UP"
	StatusDegraded Status = "DEGRADED" // Works, but needs attention, e.g. slow or cert expiring soon.
	StatusDown     Status = "DOWN"
	StatusUnknown  Status = "UNKNOWN" // Can't tell, e.g. the probe got rate limited.
)

// Reason explains why a check isn't UP. Empty when it is.
type Reason string

const (
	ReasonTimeout            Reason = "TIMEOUT"
	ReasonRefused            Reason = "REFUSED"
	ReasonReset              Reason = "RESET" // The other side aborted the connection mid-way.
	ReasonDNS                Reason = "DNS"
	ReasonTLS                Reason = "TLS"
	ReasonHTTPStatus         Reason = "HTTP_STATUS"         // Server answered, but with an error status.
	ReasonWrongStatus        Reason = "WRONG_STATUS"        // Server answered fine, but not with the status the monitor expects.
	ReasonTextMissing        Reason = "TEXT_MISSING"        // Server answered, but without the text the monitor looks for.
	ReasonRateLimited        Reason = "RATE_LIMITED"        // Server sent 429, too many requests from the probe.
	ReasonSlow               Reason = "SLOW"                // Server answered fine, but took too long.
	ReasonUnexpectedRedirect Reason = "UNEXPECTED_REDIRECT" // Redirects ended up on another site.
	ReasonCertExpiring       Reason = "CERT_EXPIRING"       // Cert is valid, but runs out soon.
	ReasonCanceled           Reason = "CANCELED"            // The probe was stopped before it finished.
	ReasonNoInternet         Reason = "NO_INTERNET"         // This machine couldn't reach the internet, so the check says nothing about the target.
	ReasonNoPing             Reason = "NO_PING"             // No ping came back, but that can have other causes than the target being down.
	ReasonOther              Reason = "OTHER"               // Failed in a way that isn't classified yet.
)

// Result holds the outcome of a single check.
type Result struct {
	Target     string // What was checked, e.g. https://example.com or tcp://example.com:443.
	Status     Status
	Reason     Reason
	StatusCode int           // 0 if no response came back.
	Latency    time.Duration // Time until the target answered (headers, handshake or lookup).
	Err        error         // nil if the target answered, even badly.
	CertExpiry time.Time     // When the cert runs out. Zero unless the target spoke TLS (https:// or tls://).
}
