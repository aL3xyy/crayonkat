// Package words turns times and reasons into text for people. The pages and
// the alerts share it, so they say the same thing the same way.
package words

import (
	"fmt"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// Span shows how long something lasted, rounded down to the largest
// useful unit. Rounding down never claims more than happened, or more than is
// left before a deadline.
func Span(d time.Duration) string {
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

// Clock shows a time of day, with the date in front when it isn't from today.
// Checks from before a restart can be days old, and outages years.
func Clock(t, now time.Time, layout string) string {
	switch {
	case t.Year() != now.Year():
		layout = "2 Jan 2006 " + layout
	case t.YearDay() != now.YearDay():
		layout = "2 Jan " + layout
	}
	return t.Format(layout)
}

// reasons has a word or two for each reason, as in "for 3 min (no answer in time)".
var reasons = map[probe.Reason]string{
	probe.ReasonTimeout:            "no answer in time",
	probe.ReasonRefused:            "connection refused",
	probe.ReasonReset:              "connection cut off",
	probe.ReasonDNS:                "DNS lookup failed",
	probe.ReasonTLS:                "certificate problem",
	probe.ReasonHTTPStatus:         "HTTP error",
	probe.ReasonWrongStatus:        "wrong status code",
	probe.ReasonTextMissing:        "text missing",
	probe.ReasonRateLimited:        "too many requests",
	probe.ReasonSlow:               "slow",
	probe.ReasonUnexpectedRedirect: "redirect",
	probe.ReasonCertExpiring:       "certificate expiring",
	probe.ReasonCanceled:           "canceled",
	probe.ReasonNoInternet:         "no internet",
	probe.ReasonNoPing:             "no answer",
	probe.ReasonOther:              "error",
}

// Reason is a probe's reason in a word or two.
func Reason(r probe.Reason) string {
	if w, ok := reasons[r]; ok {
		return w
	}
	// A reason added to the probe later still shows up, just less friendly.
	return string(r)
}
