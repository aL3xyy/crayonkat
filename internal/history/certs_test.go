package history

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

const day = 24 * time.Hour

func TestCertLimit(t *testing.T) {
	tests := []struct {
		left time.Duration
		want int
	}{
		{90 * day, 0},
		{14*day + time.Second, 0},
		{14 * day, 14},
		{7*day + time.Second, 14},
		{7 * day, 7},
		{3*day + time.Second, 7},
		{3 * day, 3},
		{day + time.Second, 3},
		{day, 1},
		{time.Minute, 1},
		{-time.Hour, 1},
	}
	for _, tt := range tests {
		if got := certLimit(tt.left); got != tt.want {
			t.Errorf("certLimit(%s) = %d, want %d", tt.left, got, tt.want)
		}
	}
	// The page turns amber by the probe's rule, so the first alert has to too.
	if certLimit(probe.CertWarnBefore) == 0 || certLimit(probe.CertWarnBefore+time.Second) != 0 {
		t.Error("the first warning doesn't start where the page's does")
	}
}

// certSite is a site in a real history file. It writes down every event, and
// says that a warning went out when told to.
type certSite struct {
	t    *testing.T
	db   *DB
	w    *Writer
	got  []string
	last CertEvent
}

func (s *certSite) start(ms ...scheduler.Monitor) {
	s.t.Helper()
	w, err := s.db.StartWriter(s.t.Context(), ms)
	if err != nil {
		s.t.Fatal(err)
	}
	w.OnCert(func(ev CertEvent) {
		s.last = ev
		s.got = append(s.got, fmt.Sprint(ev.Name, " ", ev.Days))
	})
	s.w = w
}

func (s *certSite) stop() {
	s.t.Helper()
	if err := s.w.Stop(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
}

func (s *certSite) want(want ...string) {
	s.t.Helper()
	if !slices.Equal(s.got, want) {
		s.t.Errorf("events = %q, want %q", s.got, want)
	}
	s.got = nil
}

func (s *certSite) check(m scheduler.Monitor, expiry, at time.Time) {
	s.w.Record(m, probe.Result{Status: probe.StatusUp, CertExpiry: expiry}, at)
}

func startCertSite(t *testing.T) (s *certSite, now, expiry time.Time) {
	s = &certSite{t: t, db: openDB(t, filepath.Join(t.TempDir(), "history.db"))}
	s.start(shop)
	now = time.Now()
	return s, now, now.Add(30 * day)
}

// Every limit is reported once, whatever happens in between.
func TestCertWarnings(t *testing.T) {
	s, now, expiry := startCertSite(t)
	at := func(daysLeft float64) time.Time {
		return expiry.Add(-time.Duration(daysLeft * float64(day)))
	}
	s.check(shop, expiry, now)
	s.want()
	for _, limit := range []float64{14, 7, 3, 1} {
		s.check(shop, expiry, at(limit-0.1))
		s.check(shop, expiry, at(limit-0.2)) // Not sent yet, but it's known.
		s.want(fmt.Sprint("shop ", limit))
		s.w.CertWarned(s.last)
		s.check(shop, expiry, at(limit-0.3))
		s.want("shop 0")

		s.stop()
		s.start(shop)
		s.check(shop, expiry, at(limit-0.4))
		s.want()
	}
	s.stop()
}

func TestCertNotSentBeforeARestart(t *testing.T) {
	s, _, expiry := startCertSite(t)
	s.check(shop, expiry, expiry.Add(-5*day))
	s.want("shop 7")
	s.stop()
	s.start(shop)
	s.check(shop, expiry, expiry.Add(-5*day))
	s.want("shop 7")
	s.stop()
}

func TestCertRenewed(t *testing.T) {
	s, _, old := startCertSite(t)
	renewed := old.Add(90 * day)
	s.check(shop, old, old.Add(-2*day))
	s.check(shop, renewed, old.Add(-2*day)) // Nobody has to hear about the old one now.
	s.want("shop 3", "shop 0")
	s.check(shop, renewed, renewed.Add(-13*day))
	s.want("shop 14")
	s.stop()
}

// Two servers behind one name can have different certificates. Seeing the
// other one in between must not start the warnings over.
func TestTwoCertsTakeTurns(t *testing.T) {
	s, _, old := startCertSite(t)
	fresh, at := old.Add(60*day), old.Add(-6*day)
	s.check(shop, old, at)
	s.w.CertWarned(s.last)
	s.want("shop 7")
	for range 3 {
		s.check(shop, fresh, at)
		s.check(shop, old, at)
	}
	s.want("shop 0")
	s.stop()
}

// A check without a certificate says nothing about the one that's there.
func TestNoCertChangesNothing(t *testing.T) {
	s, _, expiry := startCertSite(t)
	s.check(shop, expiry, expiry.Add(-6*day))
	s.w.Record(shop, probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout}, expiry.Add(-6*day))
	s.want("shop 7")
	s.stop()
}

func TestCertOfAChangedSite(t *testing.T) {
	s, _, expiry := startCertSite(t)
	at := expiry.Add(-6 * day)
	s.check(shop, expiry, at)
	store := named(shop, "store")
	s.w.SetMonitors(list(store), renamed("shop", "store"))
	s.check(store, expiry, at)
	s.want("shop 7", "store 7")
	s.w.SetMonitors(list(blog), scheduler.Rename{})
	s.want("store 0")
	s.stop()
}

// The warning goes out just as its site is removed and another one takes over
// its name, which deletes its row. Saving that must not fail: it would be
// tried again forever and hold up every change after it.
func TestCertWarnedForADeletedSite(t *testing.T) {
	s, _, expiry := startCertSite(t)
	twin := named(shop, "twin")
	s.w.SetMonitors(list(shop, twin), scheduler.Rename{})
	s.check(shop, expiry, expiry.Add(-6*day))
	s.w.CertWarned(s.last)
	s.stop()
	s.start(twin)
	s.w.SetMonitors(list(shop), renamed("twin", "shop")) // Deletes the old shop with its warning.
	s.w.CertWarned(CertEvent{Site: SiteID{&row{id: 1}}, Expiry: expiry, Days: 3})
	s.stop()
	wantRows(t, s.db, `SELECT count(*) FROM cert_warnings`, "0")
	wantRows(t, s.db, `SELECT name FROM monitors`, "shop")
}
