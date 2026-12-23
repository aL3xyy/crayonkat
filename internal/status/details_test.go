package status

import (
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

func TestFmtLatency(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		// Localhost TCP checks can take a fraction of a millisecond; "0 ms"
		// would read as "didn't measure".
		{300 * time.Microsecond, "<1 ms"},
		{212400 * time.Microsecond, "212 ms"},
		{999 * time.Millisecond, "999 ms"},
		{time.Second, "1.0 s"},
		{10449 * time.Millisecond, "10.4 s"},
	}
	for _, tt := range tests {
		if got := fmtLatency(tt.d); got != tt.want {
			t.Errorf("fmtLatency(%s) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestEvery(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{30 * time.Second, "30 s"},
		// humanSpan would round this down to "1 min", which is wrong for a setting.
		{90 * time.Second, "90 s"},
		{time.Minute, "1 min"},
		{15 * time.Minute, "15 min"},
		{time.Hour, "1 h"},
		{90 * time.Minute, "90 min"},
	}
	for _, tt := range tests {
		if got := every(tt.d); got != tt.want {
			t.Errorf("every(%s) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestKindOf(t *testing.T) {
	tests := []struct{ target, want string }{
		{"https://example.com", "HTTPS"},
		{"http://192.168.1.20:8096", "HTTP"},
		{"tcp://db:5432", "TCP"},
		{"dns://example.com", "DNS"},
		{"tls://example.com:443", "TLS"},
		{"nonsense", ""},
		{"game://cs2-bom2", "Game server"},
		{"game://valorant-mumbai", "Ping to Mumbai"}, // not the game's own
		{"game://gone-since", "Game server"},
	}
	for _, tt := range tests {
		if got := kindOf(tt.target); got != tt.want {
			t.Errorf("kindOf(%q) = %q, want %q", tt.target, got, tt.want)
		}
	}
}

func TestLinkOf(t *testing.T) {
	tests := []struct {
		name      string
		target    string
		showLinks bool
		want      string
	}{
		// Off by default: a shared page must not leak addresses.
		{"https, links off", "https://shop.example", false, ""},
		{"https, links on", "https://shop.example", true, "https://shop.example"},
		{"http, links on", "http://192.168.1.20:8096", true, "http://192.168.1.20:8096"},
		// A password or token in the target must not reach every visitor.
		{"credentials stripped", "https://user:secret@shop.example/health", true, "https://shop.example/health"},
		{"query stripped", "https://shop.example/health?token=abc#x", true, "https://shop.example/health"},
		// Not something a browser can open, and often an internal address.
		{"tcp never", "tcp://db.internal:5432", true, ""},
		{"dns never", "dns://example.com", true, ""},
		{"tls never", "tls://example.com:443", true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := linkOf(tt.target, tt.showLinks); got != tt.want {
				t.Errorf("linkOf() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWordOf(t *testing.T) {
	tests := []struct {
		status probe.Status
		reason probe.Reason
		want   string
	}{
		{up, "", "Up"},
		{down, probe.ReasonTimeout, "Down"},
		{unknown, probe.ReasonRateLimited, "Unknown"},
		{unknown, probe.ReasonNoInternet, "No internet"},
		{degraded, probe.ReasonSlow, "Slow"},
		{degraded, probe.ReasonCertExpiring, "Expires soon"},
	}
	for _, tt := range tests {
		if got := wordOf(tt.status, tt.reason); got != tt.want {
			t.Errorf("wordOf(%s, %s) = %q, want %q", tt.status, tt.reason, got, tt.want)
		}
	}
}

func TestReasonText(t *testing.T) {
	tests := []struct {
		name string
		c    Check
		want string
	}{
		{"timeout", Check{Status: down, Reason: probe.ReasonTimeout}, "There was no answer in time."},
		{"http status uses the code", Check{Status: down, Reason: probe.ReasonHTTPStatus, StatusCode: 503},
			"The website answered with an error: 503 Service Unavailable."},
		{"wrong status uses the code", Check{Status: down, Reason: probe.ReasonWrongStatus, StatusCode: 200},
			"The website answered with 200 OK, which isn't the expected code."},
		{"slow uses the latency", Check{Status: degraded, Reason: probe.ReasonSlow, Latency: 10400 * time.Millisecond},
			"It answered, but took 10.4 s."},
		// Every reason the probe can give needs words, or the row would
		// say nothing at all.
		{"unlisted reason", Check{Status: down, Reason: "NEW_THING"}, "The check failed (NEW_THING)."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reasonText(tt.c); got != tt.want {
				t.Errorf("reasonText() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReasonTextCoversEveryReason(t *testing.T) {
	all := []probe.Reason{
		probe.ReasonTimeout, probe.ReasonRefused, probe.ReasonReset, probe.ReasonDNS, probe.ReasonTLS,
		probe.ReasonHTTPStatus, probe.ReasonWrongStatus, probe.ReasonTextMissing, probe.ReasonRateLimited, probe.ReasonSlow, probe.ReasonUnexpectedRedirect,
		probe.ReasonCertExpiring, probe.ReasonCanceled, probe.ReasonOther,
	}
	for _, r := range all {
		if strings.HasPrefix(reasonText(Check{Reason: r}), "The check failed (") {
			t.Errorf("reason %s has no words", r)
		}
	}
}

func TestResponseText(t *testing.T) {
	tests := []struct {
		name string
		kind string
		c    Check
		want string
	}{
		{"http ok", "HTTPS", Check{Status: up, StatusCode: 200}, "200 OK"},
		{"http error", "HTTP", Check{Status: down, StatusCode: 500}, "500 Internal Server Error"},
		{"http no answer", "HTTPS", Check{Status: down}, "No response"},
		{"tcp up", "TCP", Check{Status: up}, "Port open"},
		{"dns up", "DNS", Check{Status: up}, "Address found"},
		{"tls up", "TLS", Check{Status: up}, "Certificate valid"},
		{"tls expiring", "TLS", Check{Status: degraded}, "Certificate valid"},
		{"tcp down", "TCP", Check{Status: down}, "No response"},
		// A cancel or a 429 says nothing about what the site answers.
		{"unknown", "HTTPS", Check{Status: unknown}, "–"},
		{"rate limited keeps the code", "HTTPS", Check{Status: unknown, StatusCode: 429}, "429 Too Many Requests"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := responseText(tt.kind, tt.c); got != tt.want {
				t.Errorf("responseText() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSinceText(t *testing.T) {
	now := sinceBase.Add(12 * time.Minute)
	tests := []struct {
		name   string
		checks []Check
		want   string
	}{
		// Went down at check 2 (14:01), 11 minutes ago.
		{"known start", timed(up, up, down, down), "since 14:01 (11 min)"},
		// The whole buffer is down: the real start is older than anything
		// kept, so only "over" is honest.
		{"whole buffer", timed(down, down), "for over 12 min"},
		{"nothing known", timed(unknown), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sinceText(tt.checks, now); got != tt.want {
				t.Errorf("sinceText() = %q, want %q", got, tt.want)
			}
		})
	}
	if got, want := sinceText(timed(up, down), now.AddDate(0, 0, 1)), "since 18 Dec 14:00 (24 h 11 min)"; got != want {
		t.Errorf("sinceText() a day later = %q, want %q", got, want)
	}
}

func TestOutageText(t *testing.T) {
	now := sinceBase.Add(30 * time.Minute)
	withReason := func(cs []Check, i int, r probe.Reason) []Check { cs[i].Reason = r; return cs }
	tests := []struct {
		name   string
		checks []Check
		want   string
	}{
		{"none", timed(up, up), "None in the last 30 min"},
		{"still down", withReason(timed(up, down, down), 1, probe.ReasonTimeout), "Now, since 14:00:30"},
		// Down at 14:00:30, answering again at 14:01:30.
		{"over", withReason(timed(up, down, down, up), 1, probe.ReasonRefused), "14:00:30, for 1 min (connection refused)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := outageText(tt.checks, now, true); got != tt.want {
				t.Errorf("outageText() = %q, want %q", got, tt.want)
			}
		})
	}
	tomorrow := now.AddDate(0, 0, 1)
	if got, want := outageText(timed(up, down, down), tomorrow, true), "Now, since 18 Dec 14:00:30"; got != want {
		t.Errorf("outageText() a day later = %q, want %q", got, want)
	}
	if got, want := outageText(withReason(timed(down, down, up), 0, probe.ReasonDNS), tomorrow, true), "18 Dec 14:00:00, for 1 min (DNS lookup failed)"; got != want {
		t.Errorf("outageText() a day later = %q, want %q", got, want)
	}
}

func TestCertLine(t *testing.T) {
	now := sinceBase
	day := 24 * time.Hour
	withExpiry := func(e time.Time) []Check { return []Check{{Status: up, CertExpiry: e}} }
	tests := []struct {
		name     string
		checks   []Check
		want     cert
		wantShow bool
	}{
		{"no tls", []Check{{Status: up}}, cert{}, false},
		{"far off", withExpiry(now.Add(84 * day)), cert{Date: "12 Mar 2027", Left: "84 days"}, true},
		// Same 14-day line as the probe, so the amber line and the
		// DEGRADED status always agree.
		{"inside the warning window", withExpiry(now.Add(14 * day)), cert{Date: "1 Jan 2027", Left: "14 days", Warn: true}, true},
		{"just outside", withExpiry(now.Add(14*day + time.Hour)), cert{Date: "1 Jan 2027", Left: "14 days"}, true},
		{"one day", withExpiry(now.Add(day + time.Hour)), cert{Date: "19 Dec 2026", Left: "1 day", Warn: true}, true},
		{"expired", withExpiry(now.Add(-day)), cert{Date: "17 Dec 2026", Expired: true, Warn: true}, true},
		// A failed handshake has no date; the last one seen still counts.
		{"newest known date", []Check{{Status: up, CertExpiry: now.Add(84 * day)}, {Status: down}}, cert{Date: "12 Mar 2027", Left: "84 days"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := certLine(tt.checks, now)
			if got != tt.want || ok != tt.wantShow {
				t.Errorf("certLine() = %+v, %v; want %+v, %v", got, ok, tt.want, tt.wantShow)
			}
		})
	}
}
