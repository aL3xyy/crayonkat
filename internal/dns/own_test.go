package dns

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/aL3xyy/crayonkat/internal/elevate"
)

var home = Typed{Name: "Home", V4: "192.168.1.3", V4b: "192.168.1.4", V6: "fd00::3"}

func add(t *testing.T, s *Switch, v Typed) string {
	t.Helper()
	id, err := s.Add(v)
	if err != nil || id == "" {
		t.Fatalf("add %+v: %q, %v", v, id, err)
	}
	return id
}

func choice(s *Switch, id string) Choice {
	for _, c := range s.Status().Choices {
		if c.ID == id {
			return c
		}
	}
	return Choice{}
}

func TestAddRefuses(t *testing.T) {
	for name, tt := range map[string]struct {
		in    Typed
		field string
	}{
		"no name":                {Typed{V4: "192.168.1.3"}, "name"},
		"only spaces":            {Typed{Name: "  ", V4: "192.168.1.3"}, "name"},
		"long name":              {Typed{Name: strings.Repeat("ä", 41), V4: "192.168.1.3"}, "name"},
		"two lines":              {Typed{Name: "a\nb", V4: "192.168.1.3"}, "name"},
		"taken":                  {Typed{Name: "work", V4: "192.168.1.3"}, "name"},
		"built-in name":          {Typed{Name: "cloudflare", V4: "192.168.1.3"}, "name"},
		"name of another row":    {Typed{Name: "Automatic", V4: "192.168.1.3"}, "name"},
		"no address":             {Typed{Name: "x"}, "v4"},
		"only IPv6":              {Typed{Name: "x", V6: "fd00::3"}, "v4"},
		"not an address":         {Typed{Name: "x", V4: "192.168.1"}, "v4"},
		"a website":              {Typed{Name: "x", V4: "dns.example.com"}, "v4"},
		"IPv6 in IPv4":           {Typed{Name: "x", V4: "fd00::3"}, "v4"},
		"IPv4 in IPv6":           {Typed{Name: "x", V4: "192.168.1.3", V6: "192.168.1.4"}, "v6"},
		"IPv4 dressed as IPv6":   {Typed{Name: "x", V4: "192.168.1.3", V6: "::ffff:192.168.1.4"}, "v6"},
		"link-local":             {Typed{Name: "x", V4: "192.168.1.3", V6: "fe80::1"}, "v6"},
		"with an adapter":        {Typed{Name: "x", V4: "192.168.1.3", V6: "fe80::1%12"}, "v6"},
		"zone":                   {Typed{Name: "x", V4: "192.168.1.3", V6: "fd00::3%12"}, "v6"},
		"Cloudflare, other IPv6": {Typed{Name: "x", V4: "1.1.1.1", V4b: "1.0.0.1", V6: "fd00::1"}, "v4"},
		"saved, other IPv6":      {Typed{Name: "x", V4: "10.0.0.1", V4b: "10.0.0.2", V6: "fd00::1"}, "v4"},
		"nobody's address":       {Typed{Name: "x", V4: "0.0.0.0"}, "v4"},
		"everyone's address":     {Typed{Name: "x", V4: "255.255.255.255"}, "v4"},
		"WARP's own":             {Typed{Name: "x", V4: "127.0.2.2"}, "v4"},
		"with a port":            {Typed{Name: "x", V4: "192.168.1.3:53"}, "v4"},
		"something after it":     {Typed{Name: "x", V4: "192.168.1.3,1.1.1.1"}, "v4"},
		"encrypted":              {Typed{Name: "x", V4: "192.168.1.3=tls://a.example"}, "v4"},
		"twice the same":         {Typed{Name: "x", V4: "192.168.1.3", V4b: "192.168.1.3"}, "v4b"},
		"twice the same IPv6":    {Typed{Name: "x", V4: "192.168.1.3", V6: "fd00::3", V6b: "fd00:0::3"}, "v6b"},
		"is Cloudflare":          {Typed{Name: "x", V4: "1.0.0.1"}, "v4"},
		"saved already":          {Typed{Name: "x", V4: "10.0.0.2", V4b: "10.0.0.1"}, "v4"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSwitch("", &fake{now: cable()}, nil)
			add(t, s, Typed{Name: "Work", V4: "10.0.0.1", V4b: "10.0.0.2"})
			_, err := s.Add(tt.in)
			var w Wrong
			if !errors.As(err, &w) || len(w) != 1 || w[tt.field] == "" {
				t.Errorf("got %#v, want something about %s", err, tt.field)
			}
			if n := len(s.Status().Choices); n != 5 {
				t.Errorf("%d to pick from, want 5", n)
			}
		})
	}
}

func TestAddIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crayonkat-dns.json")
	s := newSwitch(path, &fake{now: cable()}, nil)
	id := add(t, s, Typed{Name: " Home ", V4: " 192.168.1.3 ", V4b: "192.168.1.4", V6: "fd00::3"})
	work := add(t, s, Typed{Name: "Work", V4: "9.9.9.10"})
	if id == work {
		t.Fatal("two with the same ID")
	}

	s = newSwitch(path, &fake{now: cable()}, nil)
	c := choice(s, id)
	if c.Name != "Home" || !slices.Equal(c.Addrs, addrs("192.168.1.3", "192.168.1.4")) || !c.Saved || !c.Home {
		t.Errorf("after a restart: %+v", c)
	}
	if c := choice(s, work); c.Home || !c.Saved {
		t.Errorf("a public one: %+v", c)
	}
	if err := s.Remove(id); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(id); !errors.Is(err, ErrUnknown) {
		t.Errorf("removed twice: %v", err)
	}
	if err := s.Remove("cloudflare"); !errors.Is(err, ErrUnknown) {
		t.Errorf("removed a built-in one: %v", err)
	}
	if st := newSwitch(path, &fake{now: cable()}, nil).Status(); ids(st) != "auto cloudflare google quad9 "+work {
		t.Errorf("after removing it: %s", ids(st))
	}
}

// A damaged list must not stop CrayonKat or Reset, and nothing in it is lost.
func TestDamagedList(t *testing.T) {
	for name, tt := range map[string]struct {
		file string
		left int
	}{
		"not JSON":        {`[{"id":"my-a`, 0},
		"one is odd":      {`[{"id":"my-a","name":"A","v4":["fd00::1"]},{"id":"my-b","name":"B","v4":["10.0.0.1"]}]`, 1},
		"bad ID":          {`[{"id":"reset","name":"A","v4":["10.0.0.1"]}]`, 0},
		"same twice":      {`[{"id":"my-a","name":"A","v4":["10.0.0.1"]},{"id":"my-a","name":"B","v4":["10.0.0.2"]}]`, 1},
		"no address":      {`[{"id":"my-a","name":"A"}]`, 0},
		"many":            {`[{"id":"my-a","name":"A","v4":["10.0.0.1","10.0.0.2","10.0.0.3"]}]`, 0},
		"one bad address": {`[{"id":"my-a","name":"A","v4":["nope"]},{"id":"my-b","name":"B","v4":["10.0.0.1"]}]`, 1},
		"zone":            {`[{"id":"my-a","name":"A","v4":["10.0.0.1"],"v6":["fd00::3%12"]}]`, 0},
		"same addresses":  {`[{"id":"my-a","name":"A","v4":["10.0.0.1"]},{"id":"my-b","name":"B","v4":["10.0.0.1"]}]`, 1},
		"bad address":     {`[{"id":"my-a","name":"A","v4":["nope"]}]`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path, own := filepath.Join(dir, "crayonkat-dns.json"), filepath.Join(dir, "crayonkat-dns-own.json")
			if err := os.WriteFile(path, []byte(`{"{A}":{"before":["10.9.9.9"],"was":["10.9.9.9"],"set":["8.8.8.8","8.8.4.4"]}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(own, []byte(tt.file), 0o600); err != nil {
				t.Fatal(err)
			}
			c := cable()
			c.set = plain("8.8.8.8", "8.8.4.4")
			s := newSwitch(path, &fake{now: c}, nil)
			st := s.Status()
			if n := len(slices.DeleteFunc(st.Choices, func(c Choice) bool { return !c.Saved })); n != tt.left {
				t.Errorf("%d left, want %d", n, tt.left)
			}
			if !st.Changed || st.Before != "10.9.9.9" {
				t.Errorf("no way back: %+v", st)
			}
			add(t, s, Typed{Name: "New", V4: "10.0.0.7"})
			if kept, err := os.ReadFile(own + ".damaged"); err != nil || string(kept) != tt.file {
				t.Errorf("the old file is gone: %q, %v", kept, err)
			}
		})
	}
}

func TestAddLimit(t *testing.T) {
	s := newSwitch("", &fake{now: cable()}, nil)
	for i := range maxSaved {
		add(t, s, Typed{Name: strings.Repeat("x", i+1), V4: netip.AddrFrom4([4]byte{10, 0, 0, byte(i + 1)}).String()})
	}
	if _, err := s.Add(home); err == nil {
		t.Error("no limit")
	}
}

func TestPickSaved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := cable()
		c.ipv6 = true
		f := &fake{now: c}
		s := secureSwitch("", f)
		var mu = make(chan struct{}, 1)
		var tried []string
		s.try = func(_ context.Context, v server) error {
			mu <- struct{}{}
			tried = append(tried, v.String())
			<-mu
			return nil
		}
		id := add(t, s, home)
		pick(t, s, id)
		if got := texts(f.now.set); got != "192.168.1.3,192.168.1.4,fd00::3" {
			t.Errorf("set to %s", got)
		}
		slices.Sort(tried)
		if got := strings.Join(tried, ","); got != "192.168.1.3,192.168.1.4,fd00::3" {
			t.Errorf("tried %s", got)
		}
		if st := s.Status(); on(st) != id || st.Err != nil || st.Note != "" || !st.Changed {
			t.Errorf("picked: %q on, %+v", on(st), st)
		}
		// It has no encrypted address, so a mode can't just jump to Cloudflare.
		if err := s.SetMode(OnlyHTTPS); err == nil || s.Status().Busy {
			t.Errorf("encrypted: %v", err)
		}
		if err := s.SetMode(Off); err != nil || s.Status().Busy {
			t.Errorf("off, though it is: %v", err)
		}
		// Removing it changes nothing on the PC.
		asked := len(f.asked)
		if err := s.Remove(id); err != nil {
			t.Fatal(err)
		}
		if st := s.Status(); on(st) != Own || len(f.asked) != asked || !st.Changed {
			t.Errorf("removed while it's on: %q on, asked %d times, %+v", on(st), len(f.asked)-asked, st)
		}
		pick(t, s, Reset)
		if on(s.Status()) != Auto {
			t.Errorf("%q on after a reset", on(s.Status()))
		}
	})
}

// From an encrypted one to one that can't be.
func TestPickSavedEndsEncryption(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := secureSwitch("", f)
		id := add(t, s, home)
		setMode(t, s, OnlyHTTPS)
		pick(t, s, id)
		if st := s.Status(); texts(f.now.set) != "192.168.1.3,192.168.1.4" || st.Mode != Off || on(st) != id {
			t.Errorf("%s in %s, %q on", texts(f.now.set), st.Mode, on(st))
		}
		if st := s.Status(); st.Before != "Automatic" {
			t.Errorf("before: %s", st.Before)
		}
	})
}

func TestPickSavedThatIsSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := secureSwitch("", f)
		id := add(t, s, home)
		silent := map[string]bool{"192.168.1.3": true, "192.168.1.4": true}
		s.try = func(_ context.Context, v server) error {
			if silent[v.String()] {
				return errors.New("no answer")
			}
			return nil
		}
		pick(t, s, id)
		if st := s.Status(); len(f.asked) != 0 || st.Err == nil || st.Changed || on(st) != Auto {
			t.Errorf("nobody answers: asked %v, %+v", f.asked, st)
		}
		// One is enough, but it says which one is silent.
		delete(silent, "192.168.1.3")
		pick(t, s, id)
		if st := s.Status(); on(st) != id || st.Err != nil || !strings.Contains(st.Note, "192.168.1.4") || strings.Contains(st.Note, "192.168.1.3") {
			t.Errorf("one answers: %q on, %q, %v", on(st), st.Note, st.Err)
		}
		pick(t, s, Auto)
		if st := s.Status(); st.Note != "" {
			t.Errorf("the note stays: %q", st.Note)
		}
	})
}

func TestSavedWithoutIPv6(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := cable()
		c.ipv6 = true
		f := &fake{now: c}
		s := secureSwitch("", f)
		id := add(t, s, Typed{Name: "Home", V4: "192.168.1.3"})
		if !choice(s, id).NoIPv6 || choice(s, "google").NoIPv6 {
			t.Error("it has to say what IPv6 does, and only there")
		}
		pick(t, s, id)
		if st := s.Status(); on(st) != id || texts(f.now.set) != "192.168.1.3" || st.Err != nil {
			t.Errorf("%q on, set to %s, %v", on(st), texts(f.now.set), st.Err)
		}
	})
	if s := newSwitch("", &fake{now: cable()}, nil); choice(s, add(t, s, Typed{Name: "Home", V4: "192.168.1.3"})).NoIPv6 {
		t.Error("this network has no IPv6")
	}
}

func TestClearCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := secureSwitch("", f)
		press := func() Status {
			t.Helper()
			if err := s.ClearCache(); err != nil {
				t.Fatal(err)
			}
			if err := s.ClearCache(); !errors.Is(err, ErrBusy) {
				t.Errorf("twice at once: %v", err)
			}
			time.Sleep(time.Minute)
			return s.Status()
		}
		pick(t, s, "google")
		if st := s.Status(); f.cleared != 1 || st.Note != "" {
			t.Errorf("after a change: cleared %d times, %q", f.cleared, st.Note)
		}
		if st := press(); st.Busy || st.Err != nil || f.cleared != 2 || !strings.Contains(st.Note, "cleared") {
			t.Errorf("the button: %+v, %d times", st, f.cleared)
		}
		// Windows says it did, but the test name is still there. The change counts.
		f.keeps = true
		pick(t, s, "quad9")
		if st := s.Status(); on(st) != "quad9" || st.Err != nil || !strings.Contains(st.Note, "remembers") {
			t.Errorf("%q on, %q, %v", on(st), st.Note, st.Err)
		}
		if st := press(); st.Err == nil || st.Note != "" {
			t.Errorf("not cleared, and it says %q", st.Note)
		}
		// Without internet there's no way to tell, so it doesn't say it's empty.
		f.offline = true
		if st := press(); st.Err != nil || !strings.Contains(st.Note, "couldn't confirm") {
			t.Errorf("offline: %q, %v", st.Note, st.Err)
		}
		f.offline, f.keeps, f.err = false, false, elevate.ErrDeclined
		if st := press(); !errors.Is(st.Err, errNoClear) || st.Note != "" {
			t.Errorf("clicked No: %q, %v", st.Note, st.Err)
		}
	})
}

func TestAskUDP(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		buf := make([]byte, 1500)
		for i := 0; ; i++ {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var q dnsmessage.Message
			if i == 0 || q.Unpack(buf[:n]) != nil { // The first one gets lost.
				continue
			}
			q.Response = true
			reply, _ := q.Pack()
			_, _ = pc.WriteTo(reply, from)
		}
	}()
	query, err := (&dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("example.com."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}).Pack()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	reply, err := askUDP(ctx, pc.LocalAddr().String(), query)
	var m dnsmessage.Message
	if err != nil || m.Unpack(reply) != nil || !m.Response {
		t.Errorf("got %v, %v", reply, err)
	}
}

// What couldn't be read, or copied, must not be replaced by the next save.
func TestListIsNotOverwritten(t *testing.T) {
	const bad = `[{"id":"my-a`
	for name, prepare := range map[string]func(own string) error{
		// A folder in its place can't be read, on any system.
		"unreadable": func(own string) error { return os.MkdirAll(filepath.Join(own, "x"), 0o700) },
		"no copy": func(own string) error {
			return errors.Join(os.WriteFile(own, []byte(bad), 0o600), os.MkdirAll(filepath.Join(own+".damaged", "x"), 0o700))
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			own := filepath.Join(dir, "crayonkat-dns-own.json")
			if err := prepare(own); err != nil {
				t.Fatal(err)
			}
			s := newSwitch(filepath.Join(dir, "crayonkat-dns.json"), &fake{now: cable()}, nil)
			_, err := s.Add(home)
			if err == nil || !errors.Is(err, s.mineErr) {
				t.Errorf("saved over it: %v", err)
			}
			if name == "no copy" {
				if data, err := os.ReadFile(own); err != nil || string(data) != bad {
					t.Errorf("it's %q now, %v", data, err)
				}
			}
		})
	}
}

// Picked on a network without IPv6, then there is some.
func TestSavedWhenIPv6Comes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := secureSwitch("", f)
		id := add(t, s, home)
		pick(t, s, id)
		f.mu.Lock()
		f.now.ipv6 = true
		f.mu.Unlock()
		if err := s.SetMode(OnlyHTTPS); !errors.Is(err, errNoSecure) || s.Status().Busy {
			t.Errorf("it went on to another DNS: %v", err)
		}
		time.Sleep(time.Minute)
		pick(t, s, id)
		if got := texts(f.now.set); got != "192.168.1.3,192.168.1.4,fd00::3" || on(s.Status()) != id {
			t.Errorf("set to %s, %q on", got, on(s.Status()))
		}
	})
}
