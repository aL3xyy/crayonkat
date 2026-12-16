package probe

import (
	"context"
	"crypto/tls"
	"net/http"
	"strings"
)

// CheckTarget runs the right kind of check for target, picked by its scheme:
// tcp://, dns:// or tls://. Anything else is treated as an HTTP(S) URL.
// The client is only used for HTTP checks.
func CheckTarget(ctx context.Context, client *http.Client, target string) Result {
	scheme, rest, _ := strings.Cut(target, "://")
	switch scheme {
	case "tcp":
		return CheckTCP(ctx, rest)
	case "dns":
		return CheckDNS(ctx, rest)
	case "tls":
		// A zero Dialer trusts the system's certificate authorities, like a browser.
		return CheckTLS(ctx, &tls.Dialer{}, rest)
	default:
		return Check(ctx, client, target)
	}
}
