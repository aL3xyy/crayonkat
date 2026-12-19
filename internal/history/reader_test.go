package history

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// What a restart does: everything recorded by the old process comes back in
// the new one.
func TestReplayAfterARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	base := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return base.Add(time.Duration(i) * time.Minute) }
	full := probe.Result{Status: probe.StatusDegraded, Reason: probe.ReasonCertExpiring, StatusCode: 200,
		Latency: 1500 * time.Microsecond, CertExpiry: time.Date(2027, 1, 27, 0, 0, 0, 0, time.UTC)}
	refused := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonRefused}
	// Same name as shop, so its checks must not end up under shop. It sorts
	// before shop's target, so a lookup by name alone would find it first.
	oldShop := scheduler.Monitor{Name: shop.Name, Target: "https://before.example.com"}

	db := openDB(t, path)
	w, err := db.StartWriter(t.Context(), []scheduler.Monitor{oldShop, shop, blog})
	if err != nil {
		t.Fatal(err)
	}
	w.Record(shop, up, at(0)) // The fourth newest, one more than asked for.
	w.Record(shop, full, at(1))
	w.Record(oldShop, up, at(2))
	w.Record(shop, refused, at(3))
	w.Record(shop, up, at(4))
	w.Record(blog, refused, at(5))
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	added := scheduler.Monitor{Name: "new", Target: "https://new.example.com"}
	var got []string
	err = openDB(t, path).Replay(t.Context(), []scheduler.Monitor{blog, added, shop}, 3,
		func(m scheduler.Monitor, res probe.Result, at time.Time) {
			got = append(got, line(m, res, at))
		})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		line(blog, refused, at(5)),
		line(shop, full, at(1)),
		line(shop, refused, at(3)),
		line(shop, up, at(4)),
	}
	if !slices.Equal(got, want) {
		t.Errorf("replayed:\n%q\nwant:\n%q", got, want)
	}
}

func TestReplayStopsWithItsContext(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := db.Replay(ctx, []scheduler.Monitor{shop}, 3, func(scheduler.Monitor, probe.Result, time.Time) {})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Replay = %v, want context canceled", err)
	}
}

// line shows everything that has to survive, with times in UTC so they compare
// by moment. A missing certificate date has to stay the zero time.
func line(m scheduler.Monitor, res probe.Result, at time.Time) string {
	return fmt.Sprint(m.Name, m.Target, res.Status, res.Reason, res.StatusCode, res.Latency, res.CertExpiry.UTC(), res.CertExpiry.IsZero(), at.UTC())
}
