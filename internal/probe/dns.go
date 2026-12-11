package probe

import (
	"context"
	"fmt"
	"net"
	"time"
)

// CheckDNS looks up host and reports UP if it resolves to at least one address.
// Timeouts are up to the caller, through ctx.
func CheckDNS(ctx context.Context, host string) Result {
	target := "dns://" + host
	if host == "" || net.ParseIP(host) != nil {
		// Nothing to look up, so nothing was contacted.
		return Result{Target: target, Status: StatusUnknown, Err: fmt.Errorf("%q is not a hostname", host)}
	}

	start := time.Now()
	_, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	latency := time.Since(start)
	if err != nil {
		status, reason := fromError(err)
		return Result{Target: target, Status: status, Reason: reason, Latency: latency, Err: err}
	}

	return Result{Target: target, Status: StatusUp, Latency: latency}
}
