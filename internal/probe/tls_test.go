package probe

import (
	"testing"
	"time"
)

// TestFromCert checks when a certificate counts as expiring soon, no real cert needed.
func TestFromCert(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		left       time.Duration // how long until cert expires
		wantStatus Status
		wantReason Reason
	}{
		{name: "30 days left is up", left: 30 * day, wantStatus: StatusUp},
		{name: "just over 14 days is up", left: 14*day + time.Minute, wantStatus: StatusUp},
		{name: "14 days left is expiring", left: 14 * day, wantStatus: StatusDegraded, wantReason: ReasonCertExpiring},
		{name: "1 day left is expiring", left: day, wantStatus: StatusDegraded, wantReason: ReasonCertExpiring},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotStatus, gotReason := fromCert(now.Add(tt.left), now)
			if gotStatus != tt.wantStatus || gotReason != tt.wantReason {
				t.Errorf("fromCert(now+%v) = %s, %q, want %s, %q", tt.left, gotStatus, gotReason, tt.wantStatus, tt.wantReason)
			}
		})
	}
}
