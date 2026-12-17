package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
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

// ValidateTarget returns an error if target isn't something CheckTarget can
// check. Run it when monitors are loaded: a typo caught there is a clear error
// at startup, while the same typo caught by the check comes back as DOWN and
// looks like a real outage.
func ValidateTarget(target string) error {
	scheme, rest, ok := strings.Cut(target, "://")
	if !ok {
		return errors.New("no scheme, want http://, https://, tcp://, dns:// or tls://")
	}
	switch scheme {
	case "http", "https":
		u, err := url.Parse(target)
		if err != nil {
			return err
		}
		if u.Hostname() == "" {
			return errors.New("no host")
		}
	case "tcp", "tls":
		host, port, err := net.SplitHostPort(rest)
		if err != nil {
			return err
		}
		if host == "" {
			return errors.New("no host")
		}
		// Named ports like "https" would work too, but a number is clearer
		// in a monitors file and catches typos.
		if p, err := strconv.ParseUint(port, 10, 16); err != nil || p == 0 {
			return fmt.Errorf("port %q isn't a number from 1 to 65535", port)
		}
	case "dns":
		if rest == "" || net.ParseIP(rest) != nil {
			return fmt.Errorf("%q isn't a hostname", rest)
		}
	default:
		// CheckTarget matches schemes exactly, so TCP:// would quietly
		// become an HTTP check. Catch it here instead.
		return fmt.Errorf("unknown scheme %q, want http, https, tcp, dns or tls", scheme)
	}
	return nil
}
