package probe

import (
	"context"
	"net"
	"time"

	"github.com/aL3xyy/crayonkat/internal/ping"
)

// CheckTCP opens a TCP connection to addr (host:port) and closes it again.
// Timeouts are up to the caller, through ctx.
func CheckTCP(ctx context.Context, addr string) Result {
	target := "tcp://" + addr
	if _, _, err := net.SplitHostPort(addr); err != nil {
		// No usable host:port, so nothing was contacted.
		return Result{Target: target, Status: StatusUnknown, Err: err}
	}

	d := net.Dialer{Control: ping.Around}
	start := time.Now()
	conn, err := d.DialContext(ctx, "tcp", addr)
	latency := time.Since(start)
	if err != nil {
		status, reason := fromError(err)
		return Result{Target: target, Status: status, Reason: reason, Latency: latency, Err: err}
	}
	conn.Close() // Only the handshake matters, nothing gets sent.

	return Result{Target: target, Status: StatusUp, Latency: latency}
}
