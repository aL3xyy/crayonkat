package online

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// fakeNet answers dials the way the test says, and counts them.
type fakeNet struct {
	mu    sync.Mutex
	up    map[string]bool // hosts that answer; the rest fail
	hang  bool            // dials wait until they're given up on
	dials atomic.Int32
}

func (f *fakeNet) dial(ctx context.Context, _, addr string) (net.Conn, error) {
	f.dials.Add(1)
	if f.hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.up[addr] {
		a, b := net.Pipe()
		b.Close()
		return a, nil
	}
	return nil, errors.New("network is unreachable")
}

func (f *fakeNet) set(up map[string]bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.up = up
}

var hosts = []string{"1.1.1.1:443", "8.8.8.8:443"}

func newTestChecker(t *testing.T, f *fakeNet) *Checker {
	t.Helper()
	c := New(hosts, filepath.Join(t.TempDir(), "internet.json"))
	c.dial = f.dial
	// These tests are about losing the internet, so it was there once.
	c.seen = true
	return c
}

func online() map[string]bool  { return map[string]bool{"1.1.1.1:443": true, "8.8.8.8:443": true} }
func offline() map[string]bool { return nil }

func TestExplain(t *testing.T) {
	down := func(r probe.Reason) probe.Result {
		return probe.Result{Target: "https://example.com", Status: probe.StatusDown, Reason: r, Err: errors.New("x")}
	}
	tests := []struct {
		name      string
		res       probe.Result
		up        map[string]bool
		want      probe.Status
		wantWhy   probe.Reason
		wantTests bool
	}{
		// Nothing answered and the internet is gone: the site isn't to blame.
		{name: "timeout, offline", res: down(probe.ReasonTimeout), up: offline(), want: probe.StatusUnknown, wantWhy: probe.ReasonNoInternet, wantTests: true},
		{name: "dns, offline", res: down(probe.ReasonDNS), up: offline(), want: probe.StatusUnknown, wantWhy: probe.ReasonNoInternet, wantTests: true},
		{name: "other, offline", res: down(probe.ReasonOther), up: offline(), want: probe.StatusUnknown, wantWhy: probe.ReasonNoInternet, wantTests: true},
		{name: "no ping, offline", res: probe.Result{Target: "game://valorant-mumbai", Status: probe.StatusUnknown, Reason: probe.ReasonNoPing}, up: offline(), want: probe.StatusUnknown, wantWhy: probe.ReasonNoInternet, wantTests: true},
		{name: "no ping, online", res: probe.Result{Target: "game://valorant-mumbai", Status: probe.StatusUnknown, Reason: probe.ReasonNoPing}, up: online(), want: probe.StatusUnknown, wantWhy: probe.ReasonNoPing, wantTests: true},
		// Nothing answered but the internet works: the site is down.
		{name: "timeout, online", res: down(probe.ReasonTimeout), up: online(), want: probe.StatusDown, wantWhy: probe.ReasonTimeout, wantTests: true},
		{name: "one host answers", res: down(probe.ReasonTimeout), up: map[string]bool{"8.8.8.8:443": true}, want: probe.StatusDown, wantWhy: probe.ReasonTimeout, wantTests: true},
		// Something answered, so the internet works and nothing is tested.
		{name: "refused", res: down(probe.ReasonRefused), up: offline(), want: probe.StatusDown, wantWhy: probe.ReasonRefused},
		{name: "reset", res: down(probe.ReasonReset), up: offline(), want: probe.StatusDown, wantWhy: probe.ReasonReset},
		{name: "http 500", res: down(probe.ReasonHTTPStatus), up: offline(), want: probe.StatusDown, wantWhy: probe.ReasonHTTPStatus},
		{name: "bad cert", res: down(probe.ReasonTLS), up: offline(), want: probe.StatusDown, wantWhy: probe.ReasonTLS},
		{name: "up", res: probe.Result{Status: probe.StatusUp}, up: offline(), want: probe.StatusUp},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeNet{up: tt.up}
			got := newTestChecker(t, f).Explain(t.Context(), tt.res)
			if got.Status != tt.want || got.Reason != tt.wantWhy {
				t.Errorf("got %s %s, want %s %s", got.Status, got.Reason, tt.want, tt.wantWhy)
			}
			if got.Err == nil && tt.res.Err != nil {
				t.Error("the error of the check was lost")
			}
			if tested := f.dials.Load() > 0; tested != tt.wantTests {
				t.Errorf("tested the internet: %v, want %v", tested, tt.wantTests)
			}
		})
	}
}

// 50 sites timing out at once ask the internet once, not 50 times.
func TestOneTestForMany(t *testing.T) {
	f := &fakeNet{up: offline()}
	c := newTestChecker(t, f)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			res := c.Explain(t.Context(), probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout})
			if res.Reason != probe.ReasonNoInternet {
				t.Errorf("got %s", res.Reason)
			}
		})
	}
	wg.Wait()
	if n := f.dials.Load(); n != int32(len(hosts)) {
		t.Errorf("dials = %d, want %d (one test)", n, len(hosts))
	}
}

// An answer is reused for 10 seconds, then tested again.
func TestAnswerReused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeNet{up: offline()} // every test then tries both hosts, so dials count tests
		c := newTestChecker(t, f)
		timeout := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout}
		tests := func() int32 { return f.dials.Load() / int32(len(hosts)) }
		c.Explain(t.Context(), timeout)
		time.Sleep(9 * time.Second)
		c.Explain(t.Context(), timeout)
		if n := tests(); n != 1 {
			t.Fatalf("tests within 10s = %d, want 1", n)
		}
		time.Sleep(2 * time.Second)
		c.Explain(t.Context(), timeout)
		if n := tests(); n < 2 {
			t.Fatalf("tests after 11s = %d, want 2", n)
		}
	})
}

// A check that timed out has used up its time. The test gets its own 3 s,
// and a dead network can't make it wait longer.
func TestTestHasItsOwnTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeNet{hang: true}
		c := newTestChecker(t, f)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		time.Sleep(2 * time.Second) // the check's own deadline has passed
		start := time.Now()
		res := c.Explain(ctx, probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout})
		if took := time.Since(start); took != testLimit {
			t.Errorf("test took %v, want %v", took, testLimit)
		}
		if f.dials.Load() == 0 {
			t.Fatal("didn't test, the expired deadline stopped it")
		}
		if res.Reason != probe.ReasonNoInternet {
			t.Errorf("hosts that never answer should mean offline, got %s", res.Reason)
		}
	})
}

// CrayonKat stopping isn't a reason to test anything.
func TestStoppingDoesNotTest(t *testing.T) {
	f := &fakeNet{up: offline()}
	c := newTestChecker(t, f)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	res := c.Explain(ctx, probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout})
	if res.Status != probe.StatusDown || f.dials.Load() != 0 {
		t.Errorf("got %s after %d dials, want DOWN untouched", res.Status, f.dials.Load())
	}
}

// The dashboard line says since when, and goes away when something answers.
func TestOfflineSince(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeNet{up: offline()}
		c := newTestChecker(t, f)
		timeout := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout}
		if s := c.Status(); s.Offline {
			t.Fatal("offline before any test")
		}
		start := time.Now()
		c.Explain(t.Context(), timeout)
		time.Sleep(time.Minute)
		c.Explain(t.Context(), timeout)
		if s := c.Status(); !s.Offline || !s.Since.Equal(start) {
			t.Fatalf("status = %+v, want offline since the first failed test", s)
		}
		f.set(online())
		c.Explain(t.Context(), probe.Result{Status: probe.StatusUp})
		if s := c.Status(); s.Offline {
			t.Error("still offline after a site answered")
		}
	})
}

// Turned off, a failure is taken as it is.
func TestSwitch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "internet.json")
	f := &fakeNet{up: offline()}
	c := New(hosts, path)
	c.dial = f.dial
	c.seen = true
	if !c.Status().On {
		t.Fatal("should be on until someone turns it off")
	}
	c.Explain(t.Context(), probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout})
	if err := c.SetOn(false); err != nil {
		t.Fatal(err)
	}
	if s := c.Status(); s.On || s.Offline {
		t.Errorf("after turning off: %+v, want off and no offline line", s)
	}
	before := f.dials.Load()
	res := c.Explain(t.Context(), probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout})
	if res.Status != probe.StatusDown || f.dials.Load() != before {
		t.Error("turned off but still tested the internet")
	}
	// The choice is still there after a restart.
	if New(hosts, path).Status().On {
		t.Error("on again after a restart")
	}
	// No hosts at all, like -internet-hosts "", is off too.
	if New(nil, filepath.Join(t.TempDir(), "x.json")).Status().On {
		t.Error("on without hosts to test")
	}
}

// The switch is a small extra. A broken file shouldn't stop the monitoring.
func TestBrokenSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "internet.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !New(hosts, path).Status().On {
		t.Error("a broken file should mean on, the default")
	}
}

func TestParseHosts(t *testing.T) {
	tests := []struct {
		in      string
		want    []string
		wantErr bool
	}{
		{in: "1.1.1.1:443,8.8.8.8:443", want: []string{"1.1.1.1:443", "8.8.8.8:443"}},
		{in: " 1.1.1.1:443 , 9.9.9.9:53 ", want: []string{"1.1.1.1:443", "9.9.9.9:53"}},
		{in: "", want: nil},
		{in: "1.1.1.1", wantErr: true},             // no port
		{in: "1.1.1.1:http", wantErr: true},        // port must be a number
		{in: "one.one.one.one:443", wantErr: true}, // a name needs DNS, which may be what's broken
	}
	for _, tt := range tests {
		got, err := ParseHosts(tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("ParseHosts(%q) err = %v, want error: %v", tt.in, err, tt.wantErr)
			continue
		}
		if !tt.wantErr && !slices.Equal(got, tt.want) {
			t.Errorf("ParseHosts(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// A machine that never reached the test hosts (no internet on purpose, or a
// firewall that blocks them) can't lose what it never had. Its failures stay
// DOWN, or every real outage would hide as "No internet".
func TestNeverReachedIsNotOffline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeNet{up: offline()}
		c := New(hosts, filepath.Join(t.TempDir(), "internet.json"))
		c.dial = f.dial
		timeout := probe.Result{Target: "https://example.com", Status: probe.StatusDown, Reason: probe.ReasonTimeout}
		if res := c.Explain(t.Context(), timeout); res.Status != probe.StatusDown {
			t.Fatalf("never reached the hosts, got %s %s, want DOWN", res.Status, res.Reason)
		}
		if c.Status().Offline {
			t.Error("dashboard says offline about an internet it never saw")
		}
		// The internet shows up: a site answers, and that makes it test the
		// hosts once in the background. Then it goes away: now that's offline.
		f.set(online())
		time.Sleep(retryBlocked)
		c.Explain(t.Context(), probe.Result{Target: "https://example.com", Status: probe.StatusUp})
		synctest.Wait()
		if !c.seenHosts() {
			t.Fatal("a site answered, but it didn't learn that the hosts answer")
		}
		f.set(offline())
		time.Sleep(fresh)
		if res := c.Explain(t.Context(), timeout); res.Reason != probe.ReasonNoInternet {
			t.Errorf("lost the internet after having it, got %s", res.Reason)
		}
	})
}

// A target on this network doesn't need the internet, so its failure is the
// target's, whatever the internet does.
func TestLocalTargetsNotTested(t *testing.T) {
	for _, target := range []string{
		"tcp://192.168.1.10:5432", "http://10.0.0.5", "https://172.16.3.1:8443",
		"http://127.0.0.1:8080", "http://localhost:3000", "http://[::1]:80", "tcp://[fe80::1]:22",
		"http://nas.local", "https://router.lan", "http://printer.home.arpa", "http://db.internal",
		"http://nas", "dns://fileserver",
	} {
		f := &fakeNet{up: offline()}
		c := newTestChecker(t, f)
		res := c.Explain(t.Context(), probe.Result{Target: target, Status: probe.StatusDown, Reason: probe.ReasonTimeout})
		if res.Status != probe.StatusDown || f.dials.Load() != 0 {
			t.Errorf("%s: got %s after %d dials, want DOWN without a test", target, res.Status, f.dials.Load())
		}
	}
	// Public ones are still tested.
	for _, target := range []string{"https://example.com", "tcp://8.8.4.4:53", "dns://example.org", ""} {
		f := &fakeNet{up: offline()}
		res := newTestChecker(t, f).Explain(t.Context(), probe.Result{Target: target, Status: probe.StatusDown, Reason: probe.ReasonTimeout})
		if res.Reason != probe.ReasonNoInternet {
			t.Errorf("%q: got %s, want NO_INTERNET", target, res.Reason)
		}
	}
}

// A network that blocks the test hosts but not the
// internet. Sites answering mustn't make a real outage look like "No
// internet", and the dashboard mustn't flap.
func TestSitesAnswerWhileHostsBlocked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeNet{up: offline()}
		c := New(hosts, filepath.Join(t.TempDir(), "internet.json"))
		c.dial = f.dial
		for range 5 {
			c.Explain(t.Context(), probe.Result{Target: "https://a.example.com", Status: probe.StatusUp})
			synctest.Wait()
			res := c.Explain(t.Context(), probe.Result{Target: "https://b.example.org", Status: probe.StatusDown, Reason: probe.ReasonTimeout, Latency: 15 * time.Second})
			if res.Status != probe.StatusDown {
				t.Fatalf("got %s %s, want DOWN", res.Status, res.Reason)
			}
			if c.Status().Offline {
				t.Fatal("dashboard says offline while sites answer")
			}
			time.Sleep(time.Minute)
		}
	})
}

// The hosts worked once and now don't answer, but a site answered while the
// failed check ran: the internet works, so the failure is the site's.
func TestSiteAnsweredDuringTheCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeNet{up: offline()}
		c := newTestChecker(t, f) // hosts seen before
		time.Sleep(time.Minute)
		// B's check starts now and times out 15 s later. A answers at 5 s.
		time.Sleep(5 * time.Second)
		c.Explain(t.Context(), probe.Result{Target: "https://a.example.com", Status: probe.StatusUp})
		time.Sleep(10 * time.Second)
		res := c.Explain(t.Context(), probe.Result{Target: "https://b.example.org", Status: probe.StatusDown, Reason: probe.ReasonTimeout, Latency: 15 * time.Second})
		if res.Status != probe.StatusDown {
			t.Errorf("got %s %s, want DOWN: a site answered while it ran", res.Status, res.Reason)
		}
		// The next check, with no site answering during it, is offline.
		time.Sleep(time.Minute)
		res = c.Explain(t.Context(), probe.Result{Target: "https://b.example.org", Status: probe.StatusDown, Reason: probe.ReasonTimeout, Latency: 15 * time.Second})
		if res.Reason != probe.ReasonNoInternet {
			t.Errorf("got %s, want NO_INTERNET", res.Reason)
		}
	})
}

// Hosts blocked for good: sites answering every few seconds don't make it
// knock on them every 10 s, only every 5 minutes.
func TestBlockedHostsTriedEvery5Min(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeNet{up: offline()}
		c := New(hosts, filepath.Join(t.TempDir(), "internet.json"))
		c.dial = f.dial
		tests := func() int32 { return f.dials.Load() / int32(len(hosts)) }
		for range 4 { // 4 min of a site answering every minute
			c.Explain(t.Context(), probe.Result{Target: "https://a.example.com", Status: probe.StatusUp})
			synctest.Wait()
			time.Sleep(time.Minute)
		}
		if n := tests(); n != 1 {
			t.Fatalf("tests in 4 min = %d, want 1", n)
		}
		time.Sleep(time.Minute)
		c.Explain(t.Context(), probe.Result{Target: "https://a.example.com", Status: probe.StatusUp})
		synctest.Wait()
		if n := tests(); n != 2 {
			t.Errorf("tests after 5 min = %d, want 2", n)
		}
	})
}

// The ID of a game server has no dot, like the name of a machine at home.
func TestGameServerIsNotLocal(t *testing.T) {
	if isLocal("game://cs2-bom2") {
		t.Error("a dead WiFi would look like a dead game server")
	}
}

// An answer from before a check started doesn't say if the internet was there
// while it ran. A site would get the blame for a connection that just dropped.
func TestOnlineIsNotReused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeNet{up: online()}
		c := newTestChecker(t, f)
		res := func(took time.Duration) probe.Result {
			return c.Explain(t.Context(), probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout, Latency: took})
		}
		if got := res(time.Second); got.Status != probe.StatusDown {
			t.Fatalf("online: got %s", got.Status)
		}
		f.set(offline())
		time.Sleep(500 * time.Millisecond)
		if got := res(100 * time.Millisecond); got.Reason != probe.ReasonNoInternet {
			t.Errorf("started after the test: got %s %s", got.Status, got.Reason)
		}
		// A slow check can start before a test and fail long after it.
		f.set(online())
		time.Sleep(fresh)
		res(time.Second)
		f.set(offline())
		time.Sleep(5 * time.Second)
		if got := res(15 * time.Second); got.Reason != probe.ReasonNoInternet {
			t.Errorf("failed 5s after the test: got %s %s", got.Status, got.Reason)
		}
	})
}

// Sites that time out together still share one test.
func TestOnlineSharedByMany(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeNet{up: map[string]bool{hosts[1]: true}}
		c := newTestChecker(t, f)
		for range 50 {
			c.Explain(t.Context(), probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout, Latency: 15 * time.Second})
		}
		synctest.Wait()
		if n := f.dials.Load(); n != int32(len(hosts)) {
			t.Errorf("dials = %d, want %d (one test)", n, len(hosts))
		}
	})
}
