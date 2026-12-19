package status

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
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

// humanSpan shows how long something lasted, rounded down to the largest
// useful unit. It's for spans already in the past, so rounding down never
// claims more than happened.
func humanSpan(d time.Duration) string {
	// A clock stepping back can make a span negative; never show "-3 s".
	d = max(d, 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", d/time.Second)
	case d < time.Hour:
		return fmt.Sprintf("%d min", d/time.Minute)
	}
	if d >= 48*time.Hour {
		return fmt.Sprintf("%d days", d/(24*time.Hour))
	}
	h, m := d/time.Hour, d%time.Hour/time.Minute
	if m == 0 {
		return fmt.Sprintf("%d h", h)
	}
	return fmt.Sprintf("%d h %d min", h, m)
}

// clock shows a time of day, with the date in front when it isn't from today.
// Checks from before a restart can be days old, and outages years.
func clock(t, now time.Time, layout string) string {
	switch {
	case t.Year() != now.Year():
		layout = "2 Jan 2006 " + layout
	case t.YearDay() != now.YearDay():
		layout = "2 Jan " + layout
	}
	return t.Format(layout)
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
	case r == probe.ReasonSlow:
		return "Slow"
	case r == probe.ReasonCertExpiring:
		return "Cert expiring"
	case s == probe.StatusDegraded:
		return "Degraded"
	default:
		return "Unknown"
	}
}

// reasonWords explains each reason in a sentence. HTTP_STATUS and SLOW are
// missing on purpose: their sentence needs the check's numbers, see
// reasonText.
var reasonWords = map[probe.Reason]string{
	probe.ReasonTimeout:            "Timed out. No answer in time.",
	probe.ReasonRefused:            "Connection refused. Nothing is listening on that port.",
	probe.ReasonReset:              "The connection was cut off mid-way.",
	probe.ReasonDNS:                "The name didn't resolve.",
	probe.ReasonTLS:                "The certificate failed: expired, untrusted or for another name.",
	probe.ReasonUnexpectedRedirect: "Redirected to another site.",
	probe.ReasonCertExpiring:       "The certificate expires soon.",
	probe.ReasonRateLimited:        "Rate limited (429), so this check says nothing about the site.",
	probe.ReasonCanceled:           "The check was stopped before it finished.",
	probe.ReasonOther:              "The check failed with an unexpected error.",
}

// reasonShort is the one-word reason used in "14:02, for 3 min (timeout)".
var reasonShort = map[probe.Reason]string{
	probe.ReasonTimeout:            "timeout",
	probe.ReasonRefused:            "refused",
	probe.ReasonReset:              "reset",
	probe.ReasonDNS:                "DNS",
	probe.ReasonTLS:                "TLS",
	probe.ReasonHTTPStatus:         "HTTP error",
	probe.ReasonRateLimited:        "rate limited",
	probe.ReasonSlow:               "slow",
	probe.ReasonUnexpectedRedirect: "redirect",
	probe.ReasonCertExpiring:       "cert expiring",
	probe.ReasonCanceled:           "canceled",
	probe.ReasonOther:              "error",
}

// reasonText says what went wrong with a check in a sentence.
func reasonText(c Check) string {
	switch c.Reason {
	case probe.ReasonHTTPStatus:
		return fmt.Sprintf("Answered with an error: %d %s.", c.StatusCode, http.StatusText(c.StatusCode))
	case probe.ReasonSlow:
		return "Answered, but took " + fmtLatency(c.Latency) + "."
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
		return "Resolves"
	case "TLS":
		return "Handshake OK"
	}
	return "–"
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
		return "for over " + humanSpan(now.Sub(start))
	default:
		return "since " + clock(start, now, "15:04") + " (" + humanSpan(now.Sub(start)) + ")"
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
		return "None in the last " + humanSpan(now.Sub(checks[0].At))
	case o.End.IsZero() && !live:
		return clock(o.Start, now, "15:04:05") + ", still down at the last check"
	case o.End.IsZero():
		return "Now, since " + clock(o.Start, now, "15:04:05")
	default:
		return fmt.Sprintf("%s, for %s (%s)", clock(o.Start, now, "15:04:05"), humanSpan(o.End.Sub(o.Start)), reasonShort[o.Reason])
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
