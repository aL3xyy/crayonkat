package history

import (
	"fmt"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// Each case is one or more runs of the program on the same file. Times are
// minutes from base, and "now" is when the last run started.
func TestOutages(t *testing.T) {
	down := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonRefused}
	slow := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonTimeout}
	offline := probe.Result{Status: probe.StatusUnknown, Reason: probe.ReasonNoInternet}
	moved := shop
	moved.Target = "https://new.example.com"
	store := named(shop, "store")
	none := scheduler.Rename{}

	type run struct {
		list []scheduler.Monitor
		do   func(w *Writer, at func(int) time.Time)
	}
	idle := func(*Writer, func(int) time.Time) {}
	tests := []struct {
		name string
		runs []run
		// name, minute it started, minute it ended, how, and the reason
		want []string
	}{
		{"saved with its first failure", []run{{list(shop), func(w *Writer, at func(int) time.Time) {
			w.Record(shop, down, at(0))
			w.Record(shop, slow, at(1))
			w.Record(shop, up, at(2))
		}}}, []string{"shop 0 2 recovered REFUSED"}},
		{"a blip isn't", []run{{list(shop), func(w *Writer, at func(int) time.Time) {
			w.Record(shop, down, at(0))
			w.Record(shop, up, at(1))
		}}}, nil},
		{"still going on", []run{{list(shop), func(w *Writer, at func(int) time.Time) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
		}}}, []string{"shop 0 - - REFUSED"}},
		{"goes on after a restart", []run{
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(0)); w.Record(shop, down, at(1)) }},
			{list(shop), func(w *Writer, at func(int) time.Time) {
				w.Record(shop, slow, at(2))
				w.Record(shop, slow, at(3))
				w.Record(shop, up, at(4))
			}},
		}, []string{"shop 0 4 recovered REFUSED"}},
		{"a failure before and one after a restart", []run{
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, up, at(0)); w.Record(shop, down, at(1)) }},
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, slow, at(2)) }},
		}, []string{"shop 1 - - REFUSED"}},
		// A stop cancels running checks, which says nothing about the site.
		{"a canceled check in between", []run{
			{list(shop), func(w *Writer, at func(int) time.Time) {
				w.Record(shop, down, at(0))
				w.Record(shop, probe.Result{Status: probe.StatusUnknown, Reason: probe.ReasonCanceled}, at(1))
			}},
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(2)) }},
		}, []string{"shop 0 - - REFUSED"}},
		// The failure may have been the internet going away.
		{"no internet in between", []run{
			{list(shop), func(w *Writer, at func(int) time.Time) {
				w.Record(shop, down, at(0))
				w.Record(shop, probe.Result{Status: probe.StatusUnknown, Reason: probe.ReasonNoInternet}, at(1))
			}},
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(2)) }},
		}, nil},
		// Only two failures without a break count after a restart.
		{"no internet twice, then a restart", []run{
			{list(shop), func(w *Writer, at func(int) time.Time) {
				w.Record(shop, down, at(-4))
				w.Record(shop, offline, at(-3))
				w.Record(shop, down, at(-2))
				w.Record(shop, offline, at(-1))
			}},
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, slow, at(0)); w.Record(shop, down, at(1)) }},
		}, []string{"shop 0 - - TIMEOUT"}},
		// Added again, it's a new site, so its count can start over again.
		{"no internet, added again, and a restart", []run{
			{list(shop, blog), func(w *Writer, at func(int) time.Time) {
				w.Record(shop, down, at(-4))
				w.Record(shop, offline, at(-3))
			}},
			{list(blog), idle},
			{list(shop, blog), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(-2)); w.Record(shop, offline, at(-1)) }},
			{list(shop, blog), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(0)) }},
		}, nil},
		// The outage ended with the removal, so its failures aren't a new one.
		{"removed while down, and back after a restart", []run{
			{list(shop, blog), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(0)); w.Record(shop, down, at(1)) }},
			{list(blog), idle},
			{list(shop, blog), func(w *Writer, at func(int) time.Time) { w.Record(shop, slow, at(2)) }},
		}, []string{"shop 0 now removed REFUSED", "shop 1 - - REFUSED"}},
		// Nobody looked for an hour, so two failures don't make an outage.
		{"an old failure doesn't count", []run{
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(-60)) }},
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(2)) }},
		}, nil},
		{"one failure after a good check", []run{
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, up, at(0)) }},
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(1)) }},
		}, nil},
		// Nobody knows if it was up in between, so it counts as one outage.
		{"still open after a long break", []run{
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(-60)); w.Record(shop, down, at(-59)) }},
			{list(shop), func(w *Writer, at func(int) time.Time) { w.Record(shop, up, at(2)) }},
		}, []string{"shop -60 2 recovered REFUSED"}},
		{"a second one after a restart", []run{
			{list(shop), func(w *Writer, at func(int) time.Time) {
				w.Record(shop, down, at(-5))
				w.Record(shop, down, at(-4))
				w.Record(shop, up, at(-3))
			}},
			{list(shop), func(w *Writer, at func(int) time.Time) {
				w.Record(shop, slow, at(1))
				w.Record(shop, slow, at(2))
				w.Record(shop, up, at(3))
			}},
		}, []string{"shop -5 -3 recovered REFUSED", "shop 1 3 recovered TIMEOUT"}},
		{"two in a file", []run{{list(shop, blog), func(w *Writer, at func(int) time.Time) {
			w.Record(shop, down, at(0))
			w.Record(blog, down, at(0))
			w.Record(blog, down, at(1))
			w.Record(shop, down, at(1))
			w.Record(blog, up, at(2))
		}}}, []string{"blog 0 2 recovered REFUSED", "shop 0 - - REFUSED"}},
		{"a rename doesn't end it", []run{{list(shop), func(w *Writer, at func(int) time.Time) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.SetMonitors(list(store), renamed("shop", "store"))
			w.Record(store, down, at(2))
			w.Record(store, up, at(3))
		}}}, []string{"store 0 3 recovered REFUSED"}},
		{"removing the site does", []run{{list(shop, blog), func(w *Writer, at func(int) time.Time) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.SetMonitors(list(blog), none)
			w.SetMonitors(list(blog, shop), none)
			w.Record(shop, up, at(3))
		}}}, []string{"shop 0 now removed REFUSED"}},
		{"so does a new target", []run{{list(shop), func(w *Writer, at func(int) time.Time) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.SetMonitors(list(moved), none)
			w.Record(moved, down, at(2))
		}}}, []string{"shop 0 now removed REFUSED"}},
		{"removed from the file while off", []run{
			{list(shop, blog), func(w *Writer, at func(int) time.Time) { w.Record(shop, down, at(0)); w.Record(shop, down, at(1)) }},
			{list(blog), idle},
			{list(shop, blog), func(w *Writer, at func(int) time.Time) { w.Record(shop, up, at(3)) }},
		}, []string{"shop 0 now removed REFUSED"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
			base := time.Now().Truncate(time.Minute)
			at := func(i int) time.Time { return base.Add(time.Duration(i) * time.Minute) }
			for _, r := range tt.runs {
				w, err := db.StartWriter(t.Context(), r.list)
				if err != nil {
					t.Fatal(err)
				}
				r.do(w, at)
				if err := w.Stop(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			// The end of a removed site is the real clock, not one of the minutes.
			wantRows(t, db, fmt.Sprintf(`SELECT m.name, (i.started_at - ms) / 60000,
				CASE WHEN i.ended_at IS NULL THEN '-' WHEN i.ended_by = 'removed' AND abs(i.ended_at - ms) < 120000 THEN 'now' ELSE (i.ended_at - ms) / 60000 END,
				ifnull(i.ended_by, '-'), i.reason
				FROM (SELECT %d AS ms), incidents i JOIN monitors m ON m.id = i.monitor_id ORDER BY m.name, i.started_at`, base.UnixMilli()), tt.want...)
		})
	}
}

// With a full disk, checks are lost but outages are saved later.
func TestOutageSurvivesAFailedSave(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	captureLog(t)
	down := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonDNS}
	synctest.Test(t, func(t *testing.T) {
		disk := &flakyDisk{DB: db}
		w := startFake(t, t.Context(), disk)
		disk.broken = true
		w.Record(shop, down, time.Now())
		w.Record(shop, down, time.Now().Add(time.Second))
		time.Sleep(saveEvery + time.Second)
		synctest.Wait()
		disk.broken = false
		if err := w.Stop(t.Context()); err != nil {
			t.Error(err)
		}
	})
	wantRows(t, db, `SELECT (SELECT count(*) FROM checks), (SELECT count(*) FROM incidents WHERE ended_at IS NULL)`, "0 1")
}

// A commit can work and still report an error, so saving twice must not add a
// second outage.
func TestOutageSavedTwice(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
	r := &row{}
	if err := db.saveChanges(t.Context(), []change{siteChanged{r, siteOf(shop)}}); err != nil {
		t.Fatal(err)
	}
	now := time.UnixMilli(1000)
	started := outageStarted{r, r.outage}
	started.outage.Since = now
	for range 2 {
		if err := db.saveChanges(t.Context(), []change{started, outageEnded{r, now.Add(time.Second), endRecovered}}); err != nil {
			t.Fatal(err)
		}
	}
	wantRows(t, db, `SELECT started_at, ended_at FROM incidents`, "1000 2000")
}
