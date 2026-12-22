package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/aL3xyy/crayonkat/internal/ping"
)

// GameScheme is for a game server from CrayonKat's own list, by its ID there.
// CheckTarget can't check those: they need a ping, see connection.Watch.Check.
const GameScheme = "game://"

var gameID = regexp.MustCompile(`^[a-z0-9]+-[a-z0-9]+$`)

// CheckTarget runs the right kind of check for target, picked by its scheme:
// http(s)://, tcp://, dns:// or tls://. A target that fails ValidateTarget
// comes back UNKNOWN, so a typo never looks like an outage. The client and want
// are only used for HTTP checks.
func CheckTarget(ctx context.Context, client *http.Client, target string, want Expect) Result {
	// Validating here too keeps the two scheme lists from drifting apart: a
	// scheme ValidateTarget doesn't know never reaches the switch below.
	if err := ValidateTarget(target); err != nil {
		return Result{Target: target, Status: StatusUnknown, Err: err}
	}
	scheme, rest, _ := strings.Cut(target, "://")
	switch scheme {
	case "game":
		return Result{Target: target, Status: StatusUnknown, Reason: ReasonOther, Err: errors.New("only CrayonKat itself can check a game server")}
	case "tcp":
		return CheckTCP(ctx, rest)
	case "dns":
		return CheckDNS(ctx, rest)
	case "tls":
		// A zero Dialer trusts the system's certificate authorities, like a browser.
		return CheckTLS(ctx, &tls.Dialer{NetDialer: &net.Dialer{Control: ping.Around}}, rest)
	default: // http and https, the only schemes left after ValidateTarget.
		return Check(ctx, client, target, want)
	}
}

// ValidateTarget returns an error if target isn't something CheckTarget can
// check. Run it when monitors are loaded: a typo caught there is a clear error
// at startup, while the same typo caught by the check comes back as DOWN and
// looks like a real outage.
func ValidateTarget(target string) error {
	scheme, rest, ok := strings.Cut(target, "://")
	if !ok {
		return errors.New("no scheme, want http://, https://, tcp://, dns://, tls:// or game://")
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
		// No port means the scheme's default (80 or 443).
		if u.Port() != "" {
			return validPort(u.Port())
		}
	case "tcp", "tls":
		host, port, err := net.SplitHostPort(rest)
		if err != nil {
			return err
		}
		if host == "" {
			return errors.New("no host")
		}
		return validPort(port)
	case "dns":
		// A path or a port would pass the lookup's own checks and then fail as
		// DOWN DNS. An IP has nothing to resolve.
		if rest == "" || strings.ContainsAny(rest, "/:") || net.ParseIP(rest) != nil {
			return fmt.Errorf("%q isn't a hostname", rest)
		}
	case "game":
		// Not whether the server exists: when one leaves the list, the file
		// it's in still has to load.
		if !gameID.MatchString(rest) {
			return fmt.Errorf("%q isn't the ID of a game server", rest)
		}
	default:
		// CheckTarget matches schemes exactly, so TCP:// would quietly
		// become an HTTP check. Catch it here instead.
		return fmt.Errorf("unknown scheme %q, want http, https, tcp, dns, tls or game", scheme)
	}
	return nil
}

// validPort checks a port is a number from 1 to 65535. Named ports like
// "https" would work too, but a number is clearer in a monitors file and
// catches typos.
func validPort(port string) error {
	if p, err := strconv.ParseUint(port, 10, 16); err != nil || p == 0 {
		return fmt.Errorf("port %q isn't a number from 1 to 65535", port)
	}
	return nil
}
