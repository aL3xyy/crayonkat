package dns

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/elevate"
)

// fake is a Windows that takes every change, unless told otherwise.
type fake struct {
	mu    sync.Mutex
	now   card
	asked [][]server
	drop  []netip.Addr
	list  []netip.Addr // For TLS.
	err   error
	stuck bool // The change never shows up.

	cached  bool // The test name.
	keeps   bool // The cache isn't cleared, whatever the helper does.
	offline bool // No name can be looked up.
	cleared int
}

func (f *fake) card() (card, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now, nil
}

func (f *fake) ask(id string, servers []server, drop []netip.Addr) error {
	time.Sleep(3 * time.Second) // Someone reads the question.
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked, f.drop = append(f.asked, servers), drop
	if f.err == nil && !f.stuck {
		for _, v := range servers {
			if v.how() == TLS {
				f.list = append(f.list, v.addr)
			}
		}
		f.list = slices.DeleteFunc(f.list, func(a netip.Addr) bool { return slices.Contains(drop, a) })
	}
	if f.err == nil && !f.stuck && id == f.now.id {
		// The helper only starts now, and does IPv4 first.
		go func() {
			time.Sleep(time.Second)
			f.set(slices.Concat(only4(servers), only6(f.now.set)))
			time.Sleep(time.Second)
			f.set(servers)
			time.Sleep(time.Second)
			f.clear()
		}()
	}
	return f.err
}

func (f *fake) listed(a netip.Addr) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.list, a)
}

func (f *fake) set(servers []server) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now.set = servers
}

func on(s Status) string {
	for _, c := range s.Choices {
		if c.On {
			return c.ID
		}
	}
	return ""
}

func ids(s Status) string {
	var out []string
	for _, c := range s.Choices {
		out = append(out, c.ID)
	}
	return strings.Join(out, " ")
}

func pick(t *testing.T, s *Switch, id string) {
	t.Helper()
	if err := s.Pick(id); err != nil {
		t.Fatal(err)
	}
	if !s.Status().Busy {
		t.Error("not busy while Windows asks")
	}
	time.Sleep(time.Minute)
	if s.Status().Busy {
		t.Error("still busy")
	}
}

func plain(list ...string) []server {
	return unsafely(addrs(list...))
}

func cable() card { return card{id: "{A}", name: "Ethernet", given: addrs("192.168.1.1")} }

func TestPick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := newSwitch("", f, nil)
		if st := s.Status(); on(st) != Auto || st.Card != "Ethernet" || ids(st) != "auto cloudflare google quad9" {
			t.Fatalf("at first: %+v", st)
		}
		pick(t, s, "cloudflare")
		if st := s.Status(); on(st) != "cloudflare" || st.Err != nil {
			t.Fatalf("picked: %q on, %v", on(st), st.Err)
		}
		if want := plain("1.1.1.1", "1.0.0.1"); !slices.Equal(f.asked[0], want) {
			t.Errorf("asked for %v, want %v", f.asked[0], want)
		}
		// Nothing to change, so nothing to ask.
		if err := s.Pick("cloudflare"); err != nil || s.Status().Busy {
			t.Errorf("the same again: %v", err)
		}
		pick(t, s, Auto)
		if on(s.Status()) != Auto || len(f.asked) != 2 || len(f.asked[1]) != 0 {
			t.Errorf("back to automatic: %q on, asked %v", on(s.Status()), f.asked)
		}
		if err := s.Pick("nope"); !errors.Is(err, ErrUnknown) {
			t.Errorf("unknown one: %v", err)
		}
	})
}

// Windows asks the IPv6 servers too, so a router's would still get half of it.
func TestPickIPv6(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := cable()
		c.ipv6 = true
		f := &fake{now: c}
		s := newSwitch("", f, nil)
		pick(t, s, "google")
		if want := plain("8.8.8.8", "8.8.4.4", "2001:4860:4860::8888", "2001:4860:4860::8844"); !slices.Equal(f.asked[0], want) {
			t.Errorf("asked for %v", f.asked[0])
		}
		if on(s.Status()) != "google" {
			t.Errorf("%q on", on(s.Status()))
		}
	})
}

// What someone had set by hand can be picked again, also after a restart.
func TestPickOwnBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "dns.json")
		c := cable()
		c.set = plain("94.140.14.14")
		f := &fake{now: c}
		s := newSwitch(path, f, nil)
		if st := s.Status(); on(st) != Own || ids(st) != "auto cloudflare google quad9 own" {
			t.Fatalf("set by hand: %q on of %s", on(st), ids(st))
		}
		pick(t, s, "quad9")
		s = newSwitch(path, f, nil)
		if st := s.Status(); on(st) != "quad9" || ids(st) != "auto cloudflare google quad9 own" {
			t.Fatalf("after a restart: %q on of %s", on(st), ids(st))
		}
		pick(t, s, Own)
		if !slices.Equal(f.now.set, plain("94.140.14.14")) || on(s.Status()) != Own {
			t.Errorf("back: %v", f.now.set)
		}
		// It belongs to that adapter.
		f.now = card{id: "{B}", name: "WiFi"}
		if st := s.Status(); ids(st) != "auto cloudflare google quad9" {
			t.Errorf("on another adapter: %s", ids(st))
		}
	})
}

func TestPickRefused(t *testing.T) {
	for _, c := range []struct {
		name  string
		err   error
		stuck bool
		want  error
	}{
		{"clicked No", elevate.ErrDeclined, false, ErrDeclined},
		{"not taken", nil, true, errNotTaken},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &fake{now: cable(), err: c.err, stuck: c.stuck}
				s := newSwitch("", f, nil)
				pick(t, s, "google")
				if st := s.Status(); on(st) != Auto || !errors.Is(st.Err, c.want) {
					t.Errorf("%q on, %v", on(st), st.Err)
				}
				f.mu.Lock()
				f.err, f.stuck = nil, false
				f.mu.Unlock()
				pick(t, s, "google")
				if st := s.Status(); st.Err != nil {
					t.Errorf("the old error stays: %v", st.Err)
				}
			})
		})
	}
}

func TestPickOneAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := newSwitch("", f, nil)
		if err := s.Pick("google"); err != nil {
			t.Fatal(err)
		}
		if err := s.Pick("quad9"); !errors.Is(err, ErrBusy) {
			t.Errorf("second one: %v", err)
		}
		time.Sleep(time.Minute)
	})
}

// It's done once IPv6 is right too, not when Windows' question is answered.
func TestPickOnlyIPv6Changes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := cable()
		c.ipv6, c.set = true, plain("2a10:50c0::1")
		s := newSwitch("", &fake{now: c}, nil)
		if err := s.Pick(Auto); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3*time.Second + 500*time.Millisecond)
		if !s.Status().Busy {
			t.Error("done before the helper was")
		}
		time.Sleep(time.Minute)
		if st := s.Status(); st.Busy || on(st) != Auto || st.Err != nil {
			t.Errorf("in the end: %+v", st)
		}
	})
}

// With a fixed IP address no router hands out a DNS, so automatic would be none.
func TestPickFixedAddress(t *testing.T) {
	c := cable()
	c.fixed, c.set = true, plain("192.168.1.5")
	s := newSwitch("", &fake{now: c}, nil)
	if st := s.Status(); ids(st) != "cloudflare google quad9 own" || on(st) != Own {
		t.Errorf("%q on of %s", on(st), ids(st))
	}
	if err := s.Pick(Auto); !errors.Is(err, errNoAuto) || s.Status().Busy {
		t.Errorf("automatic: %v", err)
	}
}

func TestPickLocked(t *testing.T) {
	c := cable()
	c.locked = ErrTunnel
	s := newSwitch("", &fake{now: c}, nil)
	if err := s.Pick("google"); !errors.Is(err, ErrTunnel) || !errors.Is(s.Status().Locked, ErrTunnel) {
		t.Errorf("with a VPN: %v", err)
	}
}

func TestCompare(t *testing.T) {
	const ms = time.Millisecond
	times := map[string]time.Duration{"192.168.1.1:53": 30 * ms, "1.1.1.1:53": 9 * ms, "8.8.8.8:53": 20 * ms}
	s := newSwitch("", &fake{now: cable()}, func(_ context.Context, server string) (time.Duration, error) {
		if d, ok := times[server]; ok {
			return d, nil
		}
		return 0, errors.New("no answer")
	})
	if err := s.Compare(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := map[string]Choice{}
	for _, c := range s.Status().Choices {
		got[c.ID] = c
	}
	if a, q := got[Auto], got["quad9"]; a.Time != 30*ms || !a.Timed || q.Time != 0 || !q.Timed {
		t.Errorf("auto %+v, quad9 %+v", a, q)
	}
	if !got["cloudflare"].Fastest || got["google"].Fastest || got["quad9"].Fastest {
		t.Error("Cloudflare is the fastest")
	}
	// A millisecond is luck.
	times["8.8.8.8:53"] = 10 * ms
	if err := s.Compare(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, c := range s.Status().Choices {
		if c.Fastest {
			t.Errorf("%s is the fastest by 1 ms", c.ID)
		}
	}
}

// The helper runs with admin rights, so it takes nothing but this.
func TestParseOrder(t *testing.T) {
	const id = "{4F219115-5BB4-402F-A08A-5E9BD352B2A4}"
	if got, servers, _, err := parseOrder(id + "/1.1.1.1,2606:4700:4700::1111"); err != nil || got != id || len(servers) != 2 {
		t.Errorf("%q %v %v", got, servers, err)
	}
	if _, servers, _, err := parseOrder(id + "/"); err != nil || len(servers) != 0 {
		t.Errorf("automatic: %v %v", servers, err)
	}
	if order(id, plain("1.1.1.1"), nil) != id+"/1.1.1.1" {
		t.Error(order(id, plain("1.1.1.1"), nil))
	}
	for _, bad := range []string{"", id, "{A}/1.1.1.1", id + "/example.com", id + "/1.1.1.1 & calc", id + "/fe80::1%eth0", id + "/1.1.1.1,", id + "/0.0.0.0", id + "/" + strings.Repeat("1.1.1.1,", 20) + "1.1.1.1"} {
		if _, _, _, err := parseOrder(bad); err == nil {
			t.Errorf("took %q", bad)
		}
	}
}

// Cloudflare for IPv4 alone isn't all of it: the router still gets asked over
// IPv6. So it can be picked to set the rest.
func TestPickCompletesHalf(t *testing.T) {
	for _, half := range [][]server{plain("1.1.1.1"), plain("2606:4700:4700::1111")} {
		synctest.Test(t, func(t *testing.T) {
			c := cable()
			c.ipv6, c.set = true, half
			s := newSwitch("", &fake{now: c}, nil)
			if st := s.Status(); on(st) != Own {
				t.Fatalf("only %v: %q on", half, on(st))
			}
			pick(t, s, "cloudflare")
			if st := s.Status(); on(st) != "cloudflare" || st.Err != nil {
				t.Errorf("%q on, %v", on(st), st.Err)
			}
		})
	}
	// Without IPv6 one address is enough.
	c := cable()
	c.set = plain("1.1.1.1")
	if got := newSwitch("", &fake{}, nil).chosen(c); got != "cloudflare" {
		t.Errorf("without IPv6: %q", got)
	}
}

// Reset goes back to what the PC had before the first change, not the last.
func TestReset(t *testing.T) {
	for _, c := range []struct {
		name  string
		had   []server
		fixed bool
		on    string
		was   string
	}{
		{"automatic", nil, false, Auto, "Automatic"},
		{"one set by hand", plain("94.140.14.14"), false, Own, "94.140.14.14"},
		{"Google", plain("8.8.8.8", "8.8.4.4"), false, "google", "Google"},
		{"none on a fixed address", nil, true, Auto, "None"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "dns.json")
				now := cable()
				now.set, now.fixed = c.had, c.fixed
				f := &fake{now: now}
				s := newSwitch(path, f, nil)
				if st := s.Status(); st.Changed {
					t.Error("changed before anything was picked")
				}
				pick(t, s, "cloudflare")
				s = newSwitch(path, f, nil) // Also after a restart.
				pick(t, s, "quad9")
				if st := s.Status(); !st.Changed || st.Before != c.was {
					t.Errorf("changed %v, before %q, want %q", st.Changed, st.Before, c.was)
				}
				pick(t, s, Reset)
				if st := s.Status(); !slices.Equal(f.now.set, c.had) || on(st) != c.on || st.Changed || st.Err != nil {
					t.Errorf("after the reset: %v, %+v", f.now.set, st)
				}
				if err := s.Pick(Reset); err != nil || s.Status().Busy {
					t.Errorf("a second reset: %v", err)
				}
			})
		})
	}
}

// Clicking No changes nothing, so what to go back to stays too.
func TestResetAfterNo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := newSwitch("", f, nil)
		no := func(id string) {
			f.mu.Lock()
			f.err = elevate.ErrDeclined
			f.mu.Unlock()
			pick(t, s, id)
			f.mu.Lock()
			f.err = nil
			f.mu.Unlock()
		}
		no("google")
		if s.Status().Changed {
			t.Error("changed by a No")
		}
		pick(t, s, "google")
		no("quad9")
		pick(t, s, "quad9")
		if st := s.Status(); st.Before != "Automatic" {
			t.Errorf("before: %q", st.Before)
		}
	})
}

// Someone changes it in the Windows settings later. That's what counts then.
func TestResetAfterWindowsChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := newSwitch("", f, nil)
		pick(t, s, "google")
		f.set(plain("192.168.1.9"))
		if s.Status().Changed {
			t.Error("the change in Windows wasn't ours")
		}
		pick(t, s, "quad9")
		if st := s.Status(); st.Before != "192.168.1.9" {
			t.Errorf("before: %q", st.Before)
		}
	})
}

// However a change ends, what the PC had at first isn't lost.
func TestResetAfterTrouble(t *testing.T) {
	before := plain("1.1.1.1", "1.0.0.1", "2606:4700:4700::1111", "2606:4700:4700::1001")
	full := plain("8.8.8.8", "8.8.4.4", "2001:4860:4860::8888", "2001:4860:4860::8844")
	for _, c := range []struct {
		name string
		// What Windows has in the end, and if CrayonKat was closed meanwhile.
		ends    []server
		restart bool
	}{
		{"taken, but too late to see it", full, false},
		{"only IPv4 was taken", slices.Concat(only4(full), only6(before)), false},
		{"closed before the answer, not taken", before, true},
		{"closed before the answer, taken", full, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "dns.json")
				now := cable()
				now.ipv6 = true
				f := &fake{now: now}
				s := newSwitch(path, f, nil)
				pick(t, s, "cloudflare")
				f.mu.Lock()
				f.stuck = true
				f.mu.Unlock()
				if err := s.Pick("google"); err != nil {
					t.Fatal(err)
				}
				if c.restart {
					s = newSwitch(path, f, nil)
				}
				time.Sleep(time.Minute)
				f.set(c.ends)
				f.mu.Lock()
				f.stuck = false
				f.mu.Unlock()
				if st := s.Status(); !st.Changed || st.Before != "Automatic" {
					t.Errorf("changed %v, before %q", st.Changed, st.Before)
				}
				pick(t, s, "quad9")
				pick(t, s, Reset)
				if f.now.set != nil {
					t.Errorf("reset to %v", f.now.set)
				}
			})
		})
	}
}

func (f *fake) clear() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cached = f.cached && f.keeps
	f.cleared++
}

func (f *fake) askClear() error {
	time.Sleep(3 * time.Second)
	if f.err != nil {
		return f.err
	}
	go func() {
		time.Sleep(time.Second)
		f.clear()
	}()
	return nil
}

func (f *fake) remember() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cached = !f.offline
	return f.cached
}

func (f *fake) remembers() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cached
}
