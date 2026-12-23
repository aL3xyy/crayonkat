package status

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/servers"
	"github.com/aL3xyy/crayonkat/internal/words"
)

// This file turns check results into the words shown in an open row.

// fmtLatency shows a response time the way people read it: whole
// milliseconds under a second, one decimal of seconds above.
func fmtLatency(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return "<1 ms"
	case d < time.Second:
		return fmt.Sprintf("%d ms", d/time.Millisecond)
	default:
		return fmt.Sprintf("%.1f s", d.Seconds())
	}
}

// every shows a check interval exactly, since it's a setting, not a
// measurement: 90s stays "90 s" instead of rounding to "1 min".
func every(d time.Duration) string {
	switch {
	case d%time.Minute != 0:
		return fmt.Sprintf("%d s", d/time.Second)
	case d%time.Hour != 0:
		return fmt.Sprintf("%d min", d/time.Minute)
	default:
		return fmt.Sprintf("%d h", d/time.Hour)
	}
}

// kindOf is the kind of check, from the target's scheme.
func kindOf(target string) string {
	if id, ok := strings.CutPrefix(target, probe.GameScheme); ok {
		// The page can be public, and a stand-in isn't the game's server.
		if s, _ := servers.Known(id); s.StandIn {
			return s.Note()
		}
		return "Game server"
	}
	scheme, _, ok := strings.Cut(target, "://")
	if !ok {
		return ""
	}
	return strings.ToUpper(scheme)
}

// linkOf returns the target as a link, or "" when it mustn't be shown.
// Targets stay hidden unless the owner turned on -show-links, because the
// page may be public. Even then only web addresses are linked: tcp:// and
// dns:// targets can't be opened in a browser and are often internal.
func linkOf(target string, showLinks bool) string {
	if !showLinks {
		return ""
	}
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	// A password or a token in the query would reach every visitor, so only
	// the scheme, host and path are linked.
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// wordOf is the status as a word for people. DEGRADED has two causes that
// mean very different things, so it says which.
func wordOf(s probe.Status, r probe.Reason) string {
	switch {
	case s == probe.StatusUp:
		return "Up"
	case s == probe.StatusDown:
		return "Down"
	case r == probe.ReasonNoInternet:
		return "No internet"
	case r == probe.ReasonNoPing:
		return "No answer"
	case r == probe.ReasonSlow:
		return "Slow"
	case r == probe.ReasonCertExpiring:
		return "Expires soon"
	case s == probe.StatusDegraded:
		return "Problem"
	default:
		return "Unknown"
	}
}

// reasonWords explains each reason in a sentence. HTTP_STATUS, WRONG_STATUS and
// SLOW are missing on purpose: their sentence needs the check's numbers, see
// reasonText.
var reasonWords = map[probe.Reason]string{
	probe.ReasonTimeout:            "There was no answer in time.",
	probe.ReasonRefused:            "The connection was refused. Nothing answers on that port.",
	probe.ReasonReset:              "The connection was interrupted.",
	probe.ReasonDNS:                "The address for this name couldn't be found.",
	probe.ReasonTLS:                "The certificate isn't valid. It's expired, untrusted or for another name.",
	probe.ReasonUnexpectedRedirect: "The website redirected to another one.",
	probe.ReasonTextMissing:        "The website answered, but the expected text is missing.",
	probe.ReasonCertExpiring:       "The certificate expires soon.",
	probe.ReasonRateLimited:        "The website is limiting requests (429), so this check can't tell if it's up.",
	probe.ReasonCanceled:           "The check was stopped before it finished.",
	probe.ReasonNoInternet:         "CrayonKat couldn't reach the internet, so this check can't tell if the site is up.",
	probe.ReasonNoPing:             "The server didn't answer the ping. The game may still be up, because the network in between can cause this too.",
	probe.ReasonOther:              "The check failed with an unexpected error.",
}

// reasonText says what went wrong with a check in a sentence.
func reasonText(c Check) string {
	switch c.Reason {
	case probe.ReasonHTTPStatus:
		return fmt.Sprintf("The website answered with an error: %d %s.", c.StatusCode, http.StatusText(c.StatusCode))
	case probe.ReasonWrongStatus:
		return fmt.Sprintf("The website answered with %d %s, which isn't the expected code.", c.StatusCode, http.StatusText(c.StatusCode))
	case probe.ReasonSlow:
		return "It answered, but took " + fmtLatency(c.Latency) + "."
	}
	if w, ok := reasonWords[c.Reason]; ok {
		return w
	}
	// A reason added to the probe later still shows up, just less friendly.
	return fmt.Sprintf("The check failed (%s).", c.Reason)
}

// responseText is what the target answered, in the terms of its kind of check.
func responseText(kind string, c Check) string {
	switch {
	case c.StatusCode != 0:
		return fmt.Sprintf("%d %s", c.StatusCode, http.StatusText(c.StatusCode))
	case c.Status == probe.StatusDown:
		return "No response"
	case c.Status == probe.StatusUnknown:
		return "–"
	}
	switch kind {
	case "TCP":
		return "Port open"
	case "DNS":
		return "Address found"
	case "TLS":
		return "Certificate valid"
	case "HTTP", "HTTPS", "":
		return "–"
	}
	return "Answered the ping" // A game server.
}

// sinceText says how long the current state has lasted. When it fills the
// whole history the real start is older than anything kept, so it says
// "for over" instead of making up a time.
func sinceText(checks []Check, now time.Time) string {
	start, all := since(checks)
	switch {
	case start.IsZero():
		return ""
	case all:
		return "for over " + words.Span(now.Sub(start))
	default:
		return "since " + words.Clock(start, now, "15:04") + " (" + words.Span(now.Sub(start)) + ")"
	}
}

// outageText describes the newest outage among the kept checks. live says
// whether the latest check is recent: if not, nobody knows if an outage is
// still going on. checks must not be empty: a monitor with no checks shows the
// waiting text instead.
func outageText(checks []Check, now time.Time, live bool) string {
	o, ok := lastOutage(checks)
	switch {
	case !ok:
		return "None in the last " + words.Span(now.Sub(checks[0].At))
	case o.End.IsZero() && !live:
		return words.Clock(o.Start, now, "15:04:05") + ", still down at the last check"
	case o.End.IsZero():
		return "Now, since " + words.Clock(o.Start, now, "15:04:05")
	default:
		return fmt.Sprintf("%s, for %s (%s)", words.Clock(o.Start, now, "15:04:05"), words.Span(o.End.Sub(o.Start)), words.Reason(o.Reason))
	}
}

// cert is the certificate line of an open row.
type cert struct {
	Date    string // "12 Mar 2027"
	Left    string // "84 days", empty once expired
	Expired bool
	Warn    bool // inside the probe's warning window, shown amber
}

// certLine describes the newest certificate date among the checks. A failed
// handshake has no date, so the last one seen still counts. ok is false
// when the target never spoke TLS.
func certLine(checks []Check, now time.Time) (cert, bool) {
	for i := len(checks) - 1; i >= 0; i-- {
		expiry := checks[i].CertExpiry
		if expiry.IsZero() {
			continue
		}
		c := cert{
			Date: expiry.Format("2 Jan 2006"),
			// The probe's own rule, so this line and DEGRADED always agree.
			Warn: expiry.Sub(now) <= probe.CertWarnBefore,
		}
		switch days := daysLeft(expiry, now); {
		case days < 0:
			c.Expired = true
		case days == 1:
			c.Left = "1 day"
		default:
			c.Left = fmt.Sprintf("%d days", days)
		}
		return c, true
	}
	return cert{}, false
}
