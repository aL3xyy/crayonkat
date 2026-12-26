// Package online tells a dead connection from a dead site. When a check gets
// no answer at all, it tests whether this machine can reach the internet,
// and if it can't, the check says nothing about the site.
package online

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/words"
)

const (
	// DefaultHosts are Cloudflare's and Google's DNS servers: two companies,
	// two networks, and about as close to never down as anything gets. If
	// neither answers, the problem is on this side. They're IPs so the test
	// needs no DNS, which may be the very thing that broke.
	DefaultHosts = "1.1.1.1:443,8.8.8.8:443"
	// fresh is how long "no internet" is reused, so an outage isn't one test
	// after the other.
	fresh = 10 * time.Second
	// freshOnline is the same for "the internet works". It's short, because
	// then the site gets the blame, and the connection may have dropped since.
	// 50 sites timing out together still cause one test.
	freshOnline = time.Second
	// testLimit is how long a test may take. A check that timed out has
	// already used its 15 s, so the test gets its own time.
	testLimit = 3 * time.Second
	// retryBlocked is how often hosts that never answered are tried again
	// after a site answered. They may be blocked on this network for good.
	retryBlocked = 5 * time.Minute
)

// ParseHosts reads a comma-separated list of IP:port. Names aren't allowed: a
// name needs DNS, and a broken DNS would then look like a dead internet. An
// empty list turns the test off.
func ParseHosts(s string) ([]string, error) {
	var hosts []string
	for h := range strings.SplitSeq(s, ",") {
		h = strings.TrimSpace(h)
		if h == "" {
			continue
		}
		ap, err := netip.ParseAddrPort(h)
		if err != nil {
			return nil, fmt.Errorf("internet test host %q: want an IP and a port, like 1.1.1.1:443", h)
		}
		hosts = append(hosts, ap.String())
	}
	return hosts, nil
}

// Status is what the dashboard shows about the connection.
type Status struct {
	On      bool
	Offline bool      // the last test failed and nothing has answered since
	Since   time.Time // when it went offline
}

// Checker tests the connection when a check gets no answer. Safe to use from
// every worker at once.
type Checker struct {
	hosts []string
	path  string // where the switch is saved
	dial  func(ctx context.Context, network, addr string) (net.Conn, error)

	// testing lets one test run at a time. Workers that need an answer while
	// one runs wait for it and reuse it, instead of testing 50 times.
	testing sync.Mutex

	mu     sync.Mutex
	saved  settings
	tested time.Time // when the last test finished, zero before the first
	online bool      // what it found
	since  time.Time // when it went offline, zero while online
	// seen is set once a test host answered. Only then does a failed test
	// mean the internet was lost. A machine that never reaches the hosts (no
	// internet on purpose, a firewall blocking them) would otherwise hide
	// every real outage as "No internet".
	seen        bool
	warnedNever bool // the log said once that the hosts never answered
	learning    bool // a background test to set seen is running
	// lastPublic is when a site on the internet last answered a check. One
	// that answered while a failed check ran proves the internet worked, so
	// that failure is the site's, whatever the hosts say.
	lastPublic time.Time
}

type settings struct {
	Off bool `json:"off,omitzero"`
}

// New returns a checker that tests hosts, with the switch saved at path. A
// missing file means on. So does a broken one, with a warning: the switch is
// a small extra and mustn't stop the monitoring.
func New(hosts []string, path string) *Checker {
	c := &Checker{hosts: hosts, path: path, dial: (&net.Dialer{Control: ping.Around}).DialContext}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &c.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.saved = settings{}
		slog.Warn("internet check setting unreadable, keeping it on", "file", path, "err", err)
	}
	return c
}

// Explain returns res as it is, unless nothing answered the check and this
// machine can't reach the internet either. Then it's UNKNOWN with
// NO_INTERNET: no outage, no alert, and nothing in the uptime.
func (c *Checker) Explain(ctx context.Context, res probe.Result) probe.Result {
	if !c.on() {
		return res
	}
	// A target on this network doesn't need the internet: whatever happens
	// to it says nothing about the internet, and the internet says nothing
	// about it.
	local := isLocal(res.Target)
	if answered(res) {
		if !local {
			c.back()
		}
		return res
	}
	// A deadline is the check's own 15 s running out, which is exactly when
	// to test. Canceled means CrayonKat is stopping: nothing to learn.
	if local || !noAnswer(res) || errors.Is(ctx.Err(), context.Canceled) {
		return res
	}
	// Latency is how long the check ran until it failed.
	started := time.Now().Add(-res.Latency)
	if c.reachable(ctx, started) {
		return res
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.seen:
		return res // It can't lose what it never had.
	case c.lastPublic.After(started):
		return res // A site answered meanwhile: the internet works.
	}
	if c.since.IsZero() {
		c.since = time.Now()
		slog.Warn("can't reach the internet, checks that get no answer count as unknown", "tested", strings.Join(c.hosts, ","))
	}
	res.Status, res.Reason = probe.StatusUnknown, probe.ReasonNoInternet
	return res
}

// isLocal says if a target is on this machine or this network: a private,
// loopback or link-local IP, localhost, a one-word name, or a name ending in
// .local, .lan, .home.arpa or .internal. A target it can't read isn't.
func isLocal(target string) bool {
	u, err := url.Parse(target)
	if err != nil || u.Hostname() == "" || strings.HasPrefix(target, probe.GameScheme) {
		return false
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range []string{".localhost", ".local", ".lan", ".home.arpa", ".internal"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// noAnswer is a check that got nothing back at all: those are the ones a
// dead connection also causes. A refused or reset connection, an HTTP error
// or a bad certificate came from the other side, so the internet works.
func noAnswer(res probe.Result) bool {
	if res.Reason == probe.ReasonNoPing {
		return true
	}
	if res.Status != probe.StatusDown {
		return false
	}
	switch res.Reason {
	case probe.ReasonTimeout, probe.ReasonDNS, probe.ReasonOther:
		return true
	}
	return false
}

// answered is a check that heard from the other side.
func answered(res probe.Result) bool {
	switch res.Status {
	case probe.StatusUp, probe.StatusDegraded:
		return true
	case probe.StatusDown:
		return !noAnswer(res)
	}
	return res.Reason == probe.ReasonRateLimited
}

// reachable says if any of the hosts answers, for a check that began at
// started. It reuses the last answer if that still says something about it.
func (c *Checker) reachable(ctx context.Context, started time.Time) bool {
	c.testing.Lock()
	defer c.testing.Unlock()
	c.mu.Lock()
	online, age := c.online, time.Since(c.tested)
	reuse := !c.tested.IsZero() && age < fresh
	if online {
		// One from before the check says nothing about the time it ran.
		reuse = reuse && age < freshOnline && c.tested.After(started)
	}
	c.mu.Unlock()
	if reuse {
		return online
	}

	tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), testLimit)
	defer cancel()
	online = c.test(tctx)

	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.tested, c.online = now, online
	switch {
	case online:
		c.seen = true
		c.endOffline(now)
	case !c.seen && !c.warnedNever:
		c.warnedNever = true
		slog.Warn("the internet check can't reach its hosts and never could, so failures count as DOWN until one answers", "tested", strings.Join(c.hosts, ","))
	}
	return online
}

// test connects to every host at once and is done at the first that answers.
// It only opens a TCP connection and closes it: nothing is sent.
func (c *Checker) test(ctx context.Context) bool {
	ok := make(chan bool, len(c.hosts)) // buffered, so late answers don't leak
	for _, h := range c.hosts {
		go func() {
			conn, err := c.dial(ctx, "tcp", h)
			if err == nil {
				conn.Close()
			}
			ok <- err == nil
		}()
	}
	for range c.hosts {
		if <-ok {
			return true
		}
	}
	return false
}

// back is called when a public site answered a check: the internet works.
// Until the hosts were seen, it also tests them once in the background, so a
// connection lost later can be told apart. Without this, a machine whose
// checks never fail would never have tested them.
func (c *Checker) back() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.lastPublic = now
	c.endOffline(now)
	// Hosts that never answered are probably blocked here: try again every
	// 5 min, not every 10 s.
	if c.seen || c.learning || c.warnedNever && now.Sub(c.tested) < retryBlocked {
		return
	}
	c.learning = true
	go func() {
		c.reachable(context.Background(), time.Now())
		c.mu.Lock()
		c.learning = false
		c.mu.Unlock()
	}()
}

// seenHosts says if a test host ever answered.
func (c *Checker) seenHosts() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seen
}

// endOffline ends an offline spell, if there is one. mu must be held.
func (c *Checker) endOffline(now time.Time) {
	if c.since.IsZero() {
		return
	}
	slog.Info("internet is back", "offline_for", words.Span(now.Sub(c.since)))
	c.since = time.Time{}
}

func (c *Checker) on() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.saved.Off && len(c.hosts) > 0
}

// Status returns what the dashboard shows. Without hosts to test, it's off.
func (c *Checker) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	on := !c.saved.Off && len(c.hosts) > 0
	return Status{On: on, Offline: on && !c.since.IsZero(), Since: c.since}
}

// SetOn turns the test on or off and saves that. Off forgets an offline
// spell, so the dashboard line goes away with it.
func (c *Checker) SetOn(on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := settings{Off: !on}
	data, err := json.Marshal(next)
	if err == nil {
		err = files.Replace(c.path, data)
	}
	if err != nil {
		return fmt.Errorf("save internet check setting: %w", err)
	}
	c.saved = next
	if !on {
		c.since, c.tested = time.Time{}, time.Time{}
	}
	return nil
}

// Hosts lists what's tested, for the startup log.
func (c *Checker) Hosts() string {
	return strings.Join(c.hosts, ",")
}
