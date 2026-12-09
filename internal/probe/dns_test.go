package probe

import (
	"context"
	"testing"
)

// TestCheckDNS covers each way a DNS lookup can go.
func TestCheckDNS(t *testing.T) {
	tests := []struct {
		name       string
		host       string
		noTimeLeft bool // run with a deadline that's already passed
		wantStatus Status
		wantReason Reason
	}{
		{name: "localhost resolves", host: "localhost", wantStatus: StatusUp},
		{name: "unknown name is a dns failure", host: "does-not-exist.invalid", wantStatus: StatusDown, wantReason: ReasonDNS},
		{name: "no time left is a timeout", host: "example.com", noTimeLeft: true, wantStatus: StatusDown, wantReason: ReasonTimeout},
		{name: "empty name is unknown", host: "", wantStatus: StatusUnknown},
		{name: "ip is unknown", host: "1.2.3.4", wantStatus: StatusUnknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			if tt.noTimeLeft {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 0)
				defer cancel()
			}

			got := CheckDNS(ctx, tt.host)

			if got.Status != tt.wantStatus || got.Reason != tt.wantReason {
				t.Errorf("CheckDNS(%q) = %s %q, want %s %q", tt.host, got.Status, got.Reason, tt.wantStatus, tt.wantReason)
			}
		})
	}
}
