package tunnel

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type fakeRun struct {
	mu     sync.Mutex
	modes  []Mode
	closed bool
	end    func()
}

func (f *fakeRun) SetMode(m Mode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.modes = append(f.modes, m)
	return nil
}

func (f *fakeRun) Quiet() bool { return false }

func (f *fakeRun) Close() {
	time.Sleep(time.Second) // It puts things back.
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
}

// fakeSystem counts what the switch asks for.
type fakeSystem struct {
	registered, asked int
	startErr, works   error
	vpn, only6        bool
	gone              bool // Cloudflare doesn't know the account anymore.
	last              *fakeRun
	during            func() // Runs while it's checked.
}

func (f *fakeSystem) system() system {
	start := func(_ context.Context, _ account, m Mode, end func(error)) (running, error) {
		f.asked++
		time.Sleep(3 * time.Second) // Someone reads the question.
		if f.startErr != nil {
			return nil, f.startErr
		}
		f.last = &fakeRun{modes: []Mode{m}, end: func() { end(nil) }}
		return f.last, nil
	}
	return system{
		register: func(context.Context) (account, error) { f.registered++; return testAccount(), nil },
		known:    func(context.Context, account) bool { return !f.gone },
		all:      start,
		proxy:    start,
		check: func(context.Context) error {
			if f.during != nil {
				f.during()
			}
			return f.works
		},
		vpn:   func() bool { return f.vpn },
		only6: func() bool { return f.only6 },
	}
}

func testAccount() account {
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	return account{ID: "id", Token: "token", Key: key, Peer: key, V4: "172.16.0.2", V6: "2001:db8::2"}
}

// settle waits until nothing goes on anymore. Sleeping alone would do, but the race
// detector only takes Wait as proof that the others are done.
func settle() {
	time.Sleep(time.Minute)
	synctest.Wait()
}

func newTest(t *testing.T, f *fakeSystem) (*Switch, string) {
	path := filepath.Join(t.TempDir(), "tunnel.json")
	return newSwitch(t.Context(), path, f.system()), path
}

func TestOnAndOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeSystem{}
		s, path := newTest(t, f)
		if err := s.SetMode(AllUDP, false); !errors.Is(err, ErrTerms) || f.registered != 0 {
			t.Fatalf("without a yes to the terms: %v, registered %d times", err, f.registered)
		}
		if err := s.SetMode(AllUDP, true); err != nil {
			t.Fatal(err)
		}
		if err := s.SetMode(Proxy, true); !errors.Is(err, ErrBusy) {
			t.Errorf("while Windows asks: %v", err)
		}
		settle()
		if st := s.Status(); st.State != On || st.Mode != AllUDP || st.Err != nil {
			t.Fatalf("%+v", st)
		}
		// No second question from Windows: the helper can do that.
		if err := s.SetMode(AllTLS, false); err != nil {
			t.Fatal(err)
		}
		settle()
		if f.asked != 1 || s.Status().Mode != AllTLS || len(f.last.modes) != 2 {
			t.Errorf("asked %d times, %+v", f.asked, s.Status())
		}
		// The proxy is something else, so the tunnel for everything ends.
		old := f.last
		if err := s.SetMode(Proxy, false); err != nil {
			t.Fatal(err)
		}
		settle()
		if !old.closed || s.Status().Mode != Proxy || s.Status().State != On {
			t.Errorf("closed %v, %+v", old.closed, s.Status())
		}
		after := false
		s.Stop(func() error { after = f.last.closed; return nil })
		settle()
		if st := s.Status(); !after || st.State != Off || st.Mode != "" {
			t.Errorf("after stopping: %v %+v", after, st)
		}
		// The same account the next time, also after a restart.
		s = newSwitch(t.Context(), path, f.system())
		if err := s.SetMode(TrafficOnly, false); err != nil {
			t.Fatal(err)
		}
		settle()
		if f.registered != 1 {
			t.Errorf("registered %d times", f.registered)
		}
		s.Close()
		if !f.last.closed {
			t.Error("still on after Close")
		}
	})
}

// A tunnel that lets nothing through is worse than none.
func TestDoesntStayWithoutInternet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeSystem{works: errors.New("no answer")}
		s, _ := newTest(t, f)
		if err := s.SetMode(AllUDP, true); err != nil {
			t.Fatal(err)
		}
		settle()
		if st := s.Status(); st.State != Off || !errors.Is(st.Err, errNoInternet) || !f.last.closed {
			t.Errorf("%+v, closed %v", st, f.last.closed)
		}
	})
}

func TestRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeSystem{vpn: true}
		s, _ := newTest(t, f)
		if err := s.SetMode(AllUDP, true); !errors.Is(err, ErrVPN) {
			t.Errorf("with a VPN on: %v", err)
		}
		f.vpn, f.only6 = false, true
		for _, m := range []Mode{AllUDP, Proxy} {
			if err := s.SetMode(m, true); !errors.Is(err, errOnly6) {
				t.Errorf("%s without IPv4: %v", m, err)
			}
		}
		f.only6 = false
		busy := errors.New("Net Fusion is on")
		s.Refuse(func() error { return busy })
		if err := s.SetMode(AllUDP, true); !errors.Is(err, busy) {
			t.Errorf("with Net Fusion on: %v", err)
		}
		s.Refuse(func() error { return nil })
		if err := s.SetMode("teleport", true); !errors.Is(err, errNoMode) {
			t.Errorf("unknown mode: %v", err)
		}
		f.startErr = ErrDeclined
		if err := s.SetMode(AllUDP, true); err != nil {
			t.Fatal(err)
		}
		settle()
		if st := s.Status(); st.State != Off || !errors.Is(st.Err, ErrDeclined) {
			t.Errorf("clicked No: %+v", st)
		}
	})
}

// Cloudflare can delete an account. Then a new one is made, but not only
// because a network blocks the tunnel.
func TestNewAccountOnlyIfGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeSystem{startErr: errNoAnswer}
		s, _ := newTest(t, f)
		for range 2 {
			_ = s.SetMode(AllUDP, true)
			settle()
		}
		if f.registered != 1 {
			t.Errorf("blocked: registered %d times", f.registered)
		}
		f.gone = true
		_ = s.SetMode(AllUDP, true)
		settle()
		f.startErr, f.gone = nil, false
		_ = s.SetMode(AllUDP, true)
		settle()
		if f.registered != 2 || s.Status().State != On {
			t.Errorf("gone: registered %d times, %+v", f.registered, s.Status())
		}
	})
}

func TestEndsByItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeSystem{}
		s, _ := newTest(t, f)
		_ = s.SetMode(AllUDP, true)
		settle()
		f.last.end()
		if st := s.Status(); st.State != Off || !errors.Is(st.Err, errStopped) {
			t.Errorf("%+v", st)
		}
	})
}

func TestRegister(t *testing.T) {
	key := testAccount().Peer
	code := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"id":"a","token":"b","config":{"peers":[{"public_key":"` + key + `"}],"interface":{"addresses":{"v4":"172.16.0.2","v6":"2001:db8::2"}}}}`))
	}))
	defer srv.Close()
	a, err := registerAt(t.Context(), srv.URL)
	if err != nil || a.ID != "a" || a.Token != "b" || a.Peer != key || a.Accepted.IsZero() {
		t.Errorf("%v %v", a.ID, err)
	}
	if a.check() != nil {
		t.Errorf("not usable: %v", a.check())
	}
	code = http.StatusTooManyRequests
	if _, err := registerAt(t.Context(), srv.URL); !errors.Is(err, errRefused) {
		t.Errorf("refused: %v", err)
	}
	for code, want := range map[int]bool{200: true, 401: false, 404: false, 500: true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
		if got := knownAt(t.Context(), srv.URL, a); got != want {
			t.Errorf("%d: known %v", code, got)
		}
		srv.Close()
	}
}

// The helper with admin rights takes an account from the outside.
func TestBadAccount(t *testing.T) {
	for name, change := range map[string]func(*account){
		"key":     func(a *account) { a.Key = "c2hvcnQ=" },
		"peer":    func(a *account) { a.Peer = "a\nallowed_ip=0.0.0.0/0" },
		"address": func(a *account) { a.V4 = "172.16.0.2/0" },
		"v6":      func(a *account) { a.V6 = "172.16.0.2" },
	} {
		a := testAccount()
		change(&a)
		if a.check() == nil {
			t.Errorf("took a bad %s", name)
		}
	}
}

func TestUnreadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tunnel.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := newSwitch(t.Context(), path, (&fakeSystem{}).system()); s.Status().Accepted {
		t.Error("accepted, though the file says nothing")
	}
}

// Quitting or picking Off while Windows still asks, or while it's checked.
func TestStopInTheMiddle(t *testing.T) {
	for name, wait := range map[string]time.Duration{"asking": time.Second, "checking": 5 * time.Second} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &fakeSystem{during: func() { time.Sleep(10 * time.Second) }}
				s, _ := newTest(t, f)
				if err := s.SetMode(AllUDP, true); err != nil {
					t.Fatal(err)
				}
				time.Sleep(wait)
				after := false
				s.Stop(func() error { after = f.last.closed; return nil })
				if st := s.Status(); st.State != Stopping {
					t.Errorf("right after: %+v", st)
				}
				if err := s.SetMode(AllUDP, true); !errors.Is(err, ErrBusy) {
					t.Errorf("while it stops: %v", err)
				}
				s.Close()
				if st := s.Status(); !after || !f.last.closed || st.State != Off || st.Mode != "" || st.Err != nil {
					t.Errorf("then ran after the close: %v, closed %v, %+v", after, f.last.closed, st)
				}
			})
		})
	}
}

// The helper can die at any moment, also right after everything looked fine.
func TestEndsWhileChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeSystem{}
		s, _ := newTest(t, f)
		f.during = func() { f.last.end() }
		_ = s.SetMode(AllUDP, true)
		settle()
		if st := s.Status(); st.State != Off || !errors.Is(st.Err, errStopped) {
			t.Errorf("%+v", st)
		}
	})
}

// The pings that get lost while it's checked aren't an outage.
func TestNoOutageWhileChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeSystem{works: errors.New("no answer")}
		s, _ := newTest(t, f)
		var last time.Time
		var mu sync.Mutex
		s.OnSwitch(func() { mu.Lock(); last = time.Now(); mu.Unlock() })
		f.during = func() {
			for range 16 {
				time.Sleep(time.Second)
				mu.Lock()
				if gap := time.Since(last); gap > 5*time.Second {
					t.Errorf("nobody said for %v that it switches", gap)
				}
				mu.Unlock()
			}
		}
		_ = s.SetMode(AllUDP, true)
		settle()
	})
}

func TestForget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeSystem{startErr: errNoAnswer}
		s, _ := newTest(t, f)
		_ = s.SetMode(AllUDP, true)
		settle()
		s.Forget()
		if st := s.Status(); st.Err != nil || !st.Accepted {
			t.Errorf("%+v", st)
		}
	})
}
