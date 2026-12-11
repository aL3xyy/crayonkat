package probe

import (
	"context"
	"net"
	"testing"
)

// TestCheckTCP covers each way a TCP connect can go.
func TestCheckTCP(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T) (context.Context, string) // builds the case, returns a ctx and host:port to dial
		wantStatus Status
		wantReason Reason
	}{
		{
			name: "open port is up",
			setup: func(t *testing.T) (context.Context, string) {
				// Port 0 asks the OS for any free port.
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { ln.Close() })
				return t.Context(), ln.Addr().String()
			},
			wantStatus: StatusUp,
		},
		{
			name: "closed port is refused",
			setup: func(t *testing.T) (context.Context, string) {
				// Grab a free port, then close it so nothing's listening there.
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				addr := ln.Addr().String()
				ln.Close()
				return t.Context(), addr
			},
			wantStatus: StatusDown,
			wantReason: ReasonRefused,
		},
		{
			name: "no time left is a timeout",
			setup: func(t *testing.T) (context.Context, string) {
				// A deadline that's already passed, so the dial gives up straight away.
				ctx, cancel := context.WithTimeout(t.Context(), 0)
				t.Cleanup(cancel)
				return ctx, "127.0.0.1:80"
			},
			wantStatus: StatusDown,
			wantReason: ReasonTimeout,
		},
		{
			name: "cancelled check is unknown",
			setup: func(t *testing.T) (context.Context, string) {
				// Cancelled before it starts, like Ctrl+C or a shutdown. The site's state is unknown, not down.
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				return ctx, "127.0.0.1:80"
			},
			wantStatus: StatusUnknown,
			wantReason: ReasonCanceled,
		},
		{
			name: "unknown host is a dns failure",
			setup: func(t *testing.T) (context.Context, string) {
				return t.Context(), "does-not-exist.invalid:80"
			},
			wantStatus: StatusDown,
			wantReason: ReasonDNS,
		},
		{
			name: "missing port is unknown",
			setup: func(t *testing.T) (context.Context, string) {
				return t.Context(), "example.com"
			},
			wantStatus: StatusUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, addr := tt.setup(t)

			got := CheckTCP(ctx, addr)

			if got.Status != tt.wantStatus || got.Reason != tt.wantReason {
				t.Errorf("CheckTCP(%q) = %s %q, want %s %q", addr, got.Status, got.Reason, tt.wantStatus, tt.wantReason)
			}
		})
	}
}
