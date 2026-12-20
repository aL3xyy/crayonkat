package words

import (
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

func TestSpan(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{0, "0 s"},
		// A clock stepping back must not show "-3 s".
		{-3 * time.Second, "0 s"},
		{45 * time.Second, "45 s"},
		{90 * time.Second, "1 min"},
		{12*time.Minute + 59*time.Second, "12 min"},
		{time.Hour, "1 h"},
		{2*time.Hour + 5*time.Minute, "2 h 5 min"},
		{47*time.Hour + 5*time.Minute, "47 h 5 min"},
		{71 * time.Hour, "2 days"},
	}
	for _, tt := range tests {
		if got := Span(tt.d); got != tt.want {
			t.Errorf("Span(%s) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestClock(t *testing.T) {
	now := time.Date(2026, 12, 19, 0, 5, 0, 0, time.UTC)
	tests := []struct {
		at   time.Time
		want string
	}{
		{now.Add(-5 * time.Minute), "00:00"},
		// Minutes ago, but already yesterday.
		{now.Add(-6 * time.Minute), "18 Dec 23:59"},
		{now.AddDate(0, -1, 0), "19 Nov 00:05"},
		{now.AddDate(-1, 0, 0), "19 Dec 2025 00:05"},
	}
	for _, tt := range tests {
		if got := Clock(tt.at, now, "15:04"); got != tt.want {
			t.Errorf("Clock(%s) = %q, want %q", tt.at, got, tt.want)
		}
	}
}

func TestEveryReasonHasWords(t *testing.T) {
	for _, r := range []probe.Reason{
		probe.ReasonTimeout, probe.ReasonRefused, probe.ReasonReset, probe.ReasonDNS, probe.ReasonTLS,
		probe.ReasonHTTPStatus, probe.ReasonWrongStatus, probe.ReasonTextMissing, probe.ReasonRateLimited, probe.ReasonSlow, probe.ReasonUnexpectedRedirect,
		probe.ReasonCertExpiring, probe.ReasonCanceled, probe.ReasonOther,
	} {
		if _, ok := reasons[r]; !ok {
			t.Errorf("reason %s has no words", r)
		}
	}
	if got := Reason("BRAND_NEW"); got != "BRAND_NEW" {
		t.Errorf("an unknown reason = %q, want it as it is", got)
	}
}
