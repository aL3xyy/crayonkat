package alert

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// phone collects the first line of every message, with the time it came.
type phone struct {
	mu    sync.Mutex
	start time.Time
	fail  func() error // nil means every message arrives
	tries []string
	got   []string
	sent  []string
}

func (p *phone) send(_ context.Context, due Due) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	at := time.Since(p.start).Round(time.Second).String()
	p.tries = append(p.tries, at)
	if p.fail != nil {
		if err := p.fail(); err != nil {
			return err
		}
	}
	text, _, _ := strings.Cut(Messages{}.about(due, time.Now()), "\n")
	p.got = append(p.got, at+" "+text)
	return nil
}

func (p *phone) noteSent(id history.OutageID, kind history.AlertKind) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, []string{"down", "back"}[kind])
}

func (p *phone) noteWarned(ev history.CertEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, fmt.Sprint("cert ", ev.Days))
}

// sites makes events the way the history does, so their ids are real.
type sites struct {
	t  *testing.T
	w  *history.Writer
	ms []scheduler.Monitor
}

func (s *sites) record(name string, statuses ...probe.Status) {
	for _, m := range s.ms {
		if m.Name == name {
			for _, st := range statuses {
				s.w.Record(m, probe.Result{Status: st, Reason: probe.ReasonTimeout}, time.Now())
				time.Sleep(time.Second)
			}
		}
	}
}

const (
	dn = probe.StatusDown
	up = probe.StatusUp
)

// try runs do with an Alerter that's connected to a history file and a fake
// phone.
func try(t *testing.T, p *phone, do func(s *sites, a *Alerter)) {
	t.Helper()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	db, err := history.Open(t.Context(), t.TempDir()+"/history.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	synctest.Test(t, func(t *testing.T) {
		s := &sites{t: t}
		for _, n := range []string{"shop", "blog", "api"} {
			s.ms = append(s.ms, scheduler.Monitor{Name: n, Target: "https://" + n + ".example", Interval: time.Minute})
		}
		if s.w, err = db.StartWriter(t.Context(), s.ms); err != nil {
			t.Fatal(err)
		}
		p.start = time.Now()
		a := Start(t.Context(), p.noteSent, func(ev history.CertEvent) { p.noteWarned(ev); s.w.CertWarned(ev) })
		a.Use(p.send)
		if err := s.w.OnOutage(t.Context(), a.Notify); err != nil {
			t.Fatal(err)
		}
		s.w.OnCert(a.NotifyCert)
		do(s, a)
		if err := s.w.Stop(t.Context()); err != nil {
			t.Error(err)
		}
	})
}

func stop(t *testing.T, a *Alerter) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	a.Stop(ctx)
}

func want(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q\nwant %q", what, got, want)
	}
}

func TestDownAndBack(t *testing.T) {
	p := &phone{}
	try(t, p, func(s *sites, a *Alerter) {
		s.record("shop", dn, up) // A blip.
		s.record("shop", dn, dn)
		time.Sleep(time.Minute)
		s.record("shop", dn, up, up)
		time.Sleep(time.Minute)
		stop(t, a)
	})
	if len(p.got) != 2 || !strings.HasPrefix(p.got[0], "8s 🔴 shop has been down") || !strings.HasPrefix(p.got[1], "1m10s 🟢 shop is back up after 1 min") {
		t.Errorf("got %q, want one alert each", p.got)
	}
	want(t, "noted as sent", p.sent, "down", "back")
}

func TestManyInOneMessage(t *testing.T) {
	p := &phone{}
	try(t, p, func(s *sites, a *Alerter) {
		s.record("shop", dn, dn)
		s.record("blog", dn, dn)
		time.Sleep(time.Minute)
		stop(t, a)
	})
	want(t, "messages", p.got, "6s 🔴 2 sites are down")
	want(t, "noted as sent", p.sent, "down", "down")
}

func TestTriedUntilItWorks(t *testing.T) {
	p := &phone{}
	offline := true
	p.fail = func() error {
		if offline {
			return errors.New("no internet")
		}
		return nil
	}
	try(t, p, func(s *sites, a *Alerter) {
		s.record("shop", dn, dn)
		s.record("blog", dn, dn)
		time.Sleep(20 * time.Minute)
		s.record("shop", up)
		p.mu.Lock()
		offline = false
		if n := len(p.tries); n < 7 || n > 10 {
			t.Errorf("tried %d times in 20 minutes: %v", n, p.tries)
		}
		p.mu.Unlock()
		time.Sleep(10 * time.Minute)
		stop(t, a)
	})
	// One message for both: shop came back without anyone hearing about it.
	if len(p.got) != 1 || !strings.Contains(p.got[0], "🔴 blog has been down") {
		t.Errorf("got %q, want one message", p.got)
	}
	want(t, "noted as sent", p.sent, "down", "back", "down")
}

// A long problem yesterday doesn't slow down the alerts of today.
func TestStartsOverAfterASuccess(t *testing.T) {
	p := &phone{}
	failUntil := 20 * time.Minute
	p.fail = func() error {
		if time.Since(p.start) < failUntil {
			return errors.New("no internet")
		}
		return nil
	}
	try(t, p, func(s *sites, a *Alerter) {
		s.record("shop", dn, dn)
		time.Sleep(time.Hour)
		p.mu.Lock()
		p.tries = nil
		failUntil = time.Since(p.start) + 10*time.Second
		p.mu.Unlock()
		s.record("blog", dn, dn)
		time.Sleep(time.Minute)
		p.mu.Lock()
		if len(p.tries) != 2 || len(p.got) != 2 {
			t.Errorf("tries = %v, messages = %q, want a second try within seconds", p.tries, p.got)
		}
		p.mu.Unlock()
		stop(t, a)
	})
}

func TestWaitsAsLongAsAsked(t *testing.T) {
	p := &phone{}
	first := true
	p.fail = func() error {
		if first {
			first = false
			return fmt.Errorf("wrapped: %w", &WaitError{For: 90 * time.Second, Err: errors.New("slow down")})
		}
		return nil
	}
	try(t, p, func(s *sites, a *Alerter) {
		s.record("shop", dn, dn)
		time.Sleep(5 * time.Minute)
		stop(t, a)
	})
	want(t, "tries", p.tries, "6s", "1m36s")
}

func TestRemovedSite(t *testing.T) {
	p := &phone{}
	try(t, p, func(s *sites, a *Alerter) {
		s.record("shop", dn, dn)
		time.Sleep(time.Minute)
		s.record("blog", dn, dn)
		// Both go: shop was reported, blog not yet. Neither came back.
		s.w.SetMonitors(s.ms[2:], scheduler.Rename{})
		time.Sleep(time.Minute)
		stop(t, a)
	})
	if len(p.got) != 1 || !strings.Contains(p.got[0], "shop has been down") {
		t.Errorf("got %q, want only that shop is down", p.got)
	}
}

func TestRenamedWhileDown(t *testing.T) {
	p := &phone{}
	try(t, p, func(s *sites, a *Alerter) {
		s.record("shop", dn, dn)
		time.Sleep(time.Minute)
		s.ms[0].Name = "store"
		s.w.SetMonitors(s.ms, scheduler.Rename{From: "shop", To: "store"})
		s.record("store", up)
		time.Sleep(time.Minute)
		stop(t, a)
	})
	if len(p.got) != 2 || !strings.Contains(p.got[1], "store is back up") {
		t.Errorf("got %q, want store back up", p.got)
	}
}

// An alert from the last second before a stop doesn't wait for a batch.
func TestStopSendsRightAway(t *testing.T) {
	p := &phone{}
	try(t, p, func(s *sites, a *Alerter) {
		s.record("shop", dn, dn)
		stop(t, a)
	})
	if len(p.got) != 1 || !strings.HasPrefix(p.got[0], "2s 🔴") {
		t.Errorf("got %q, want it right at the stop", p.got)
	}
}

func TestStopDoesntHang(t *testing.T) {
	slog.SetDefault(slog.New(slog.NewTextHandler(new(bytes.Buffer), nil)))
	synctest.Test(t, func(t *testing.T) {
		stuck := func(ctx context.Context, _ Due) error { <-ctx.Done(); return ctx.Err() }
		a := Start(t.Context(), func(history.OutageID, history.AlertKind) { t.Error("noted as sent") }, nil)
		a.Use(stuck)
		a.Notify(history.OutageEvent{Name: "shop", Start: time.Now()})
		time.Sleep(batchFor + time.Second) // It's in the middle of sending.
		start := time.Now()
		stop(t, a)
		if took := time.Since(start); took != 2*time.Second {
			t.Errorf("Stop took %s, want 2s", took)
		}
	})
}

// Turned on in the dashboard while shop is already down.
func TestTurnedOnLater(t *testing.T) {
	p := &phone{}
	try(t, p, func(s *sites, a *Alerter) {
		a.Use(nil)
		s.record("shop", dn, dn)
		s.record("blog", dn, dn, up) // Over before anyone wanted to know.
		time.Sleep(time.Minute)
		p.mu.Lock()
		if len(p.tries) != 0 {
			t.Errorf("sent %q while alerts were off", p.got)
		}
		p.mu.Unlock()
		a.Use(p.send)
		time.Sleep(time.Minute)
		stop(t, a)
	})
	if len(p.got) != 1 || !strings.Contains(p.got[0], "🔴 shop has been down") {
		t.Errorf("got %q, want only that shop is down", p.got)
	}
}

// Down was sent, then alerts were off while it came back. That's noted as
// done, or a restart would report it days later.
func TestTurnedOffBeforeTheEnd(t *testing.T) {
	p := &phone{}
	try(t, p, func(s *sites, a *Alerter) {
		s.record("shop", dn, dn)
		time.Sleep(time.Minute)
		a.Use(nil)
		s.record("shop", up)
		time.Sleep(time.Minute)
		a.Use(p.send)
		time.Sleep(time.Minute)
		stop(t, a)
	})
	if len(p.got) != 1 {
		t.Errorf("got %q, want only the first alert", p.got)
	}
	want(t, "noted as sent", p.sent, "down", "back")
}

// The webhook was deleted. New settings are tried right away, not after the
// five minutes the old ones had to wait.
func TestNewSettingsGoFirst(t *testing.T) {
	p, broken := &phone{}, errors.New("deleted")
	try(t, p, func(s *sites, a *Alerter) {
		a.Use(func(context.Context, Due) error { return broken })
		s.record("shop", dn, dn)
		time.Sleep(time.Hour)
		if !errors.Is(a.Failing(), broken) {
			t.Errorf("Failing = %v, want %v", a.Failing(), broken)
		}
		a.Use(p.send)
		time.Sleep(10 * time.Second)
		p.mu.Lock()
		if len(p.got) != 1 || a.Failing() != nil {
			t.Errorf("after 10s: got %q, Failing = %v", p.got, a.Failing())
		}
		p.mu.Unlock()
		stop(t, a)
	})
}

// cert records a check that found a certificate with this much time left.
func (s *sites) cert(m scheduler.Monitor, left time.Duration) {
	s.w.Record(m, probe.Result{Status: up, CertExpiry: time.Now().Add(left)}, time.Now())
}

func TestCertWarning(t *testing.T) {
	p := &phone{}
	try(t, p, func(s *sites, a *Alerter) {
		expiry := time.Now().Add(8 * 24 * time.Hour)
		// A check every hour until a day after the 7 day limit.
		for time.Until(expiry) > 6*24*time.Hour {
			s.cert(s.ms[0], time.Until(expiry))
			time.Sleep(time.Hour)
		}
		stop(t, a)
	})
	want(t, "noted as sent", p.sent, "cert 14", "cert 7")
	if len(p.got) != 2 || !strings.Contains(p.got[0], "shop expires in 7 days") || !strings.Contains(p.got[1], "shop expires in 6 days") {
		t.Errorf("got %q, want one warning at 14 and one at 7 days", p.got)
	}
}

// Nothing can be sent, and meanwhile the certificate is renewed.
func TestCertRenewedBeforeItWasSent(t *testing.T) {
	p := &phone{}
	try(t, p, func(s *sites, a *Alerter) {
		a.Use(nil)
		s.cert(s.ms[0], 24*time.Hour)
		s.cert(s.ms[1], 48*time.Hour)
		time.Sleep(time.Minute)
		s.cert(s.ms[0], 90*24*time.Hour)
		a.Use(p.send)
		time.Sleep(time.Minute)
		stop(t, a)
	})
	if len(p.got) != 1 || !strings.Contains(p.got[0], "blog expires in 47 h") {
		t.Errorf("got %q, want only blog", p.got)
	}
}

// A failed try keeps the warning, like one about an outage.
func TestCertTriedAgain(t *testing.T) {
	p := &phone{}
	p.fail = func() error {
		if len(p.tries) < 3 {
			return errors.New("no internet")
		}
		return nil
	}
	try(t, p, func(s *sites, a *Alerter) {
		s.cert(s.ms[0], 48*time.Hour)
		time.Sleep(time.Hour)
		stop(t, a)
	})
	if len(p.tries) != 3 || len(p.got) != 1 {
		t.Errorf("tries = %v, messages = %q, want the third to arrive", p.tries, p.got)
	}
	want(t, "noted as sent", p.sent, "cert 3")
}
