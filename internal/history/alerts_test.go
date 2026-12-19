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

// What's told again after a restart, by what went out before it.
func TestAlertsAfterARestart(t *testing.T) {
	down := probe.Result{Status: probe.StatusDown, Reason: probe.ReasonDNS}
	store := named(shop, "store")
	tests := []struct {
		name string
		// Runs before the restart. ids has the outages so far.
		do   func(w *Writer, at func(int) time.Time, ids *[]OutageID)
		list []scheduler.Monitor // After the restart.
		want []string
	}{
		{"nobody knows yet", func(w *Writer, at func(int) time.Time, ids *[]OutageID) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
		}, list(shop), []string{"shop DNS down told=false"}},
		{"down was sent", func(w *Writer, at func(int) time.Time, ids *[]OutageID) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.AlertSent((*ids)[0], DownAlert)
		}, list(shop), []string{"shop DNS down told=true"}},
		{"came back, only down was sent", func(w *Writer, at func(int) time.Time, ids *[]OutageID) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.AlertSent((*ids)[0], DownAlert)
			w.Record(shop, up, at(2))
		}, list(shop), []string{"shop DNS back told=true"}},
		{"both were sent", func(w *Writer, at func(int) time.Time, ids *[]OutageID) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.AlertSent((*ids)[0], DownAlert)
			w.Record(shop, up, at(2))
			w.AlertSent((*ids)[0], RecoveredAlert)
		}, list(shop), nil},
		// Like every outage from before the alerts were turned on.
		{"over, and never told", func(w *Writer, at func(int) time.Time, ids *[]OutageID) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.Record(shop, up, at(2))
		}, list(shop), nil},
		{"removed from the file", func(w *Writer, at func(int) time.Time, ids *[]OutageID) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.AlertSent((*ids)[0], DownAlert)
		}, list(blog), nil},
		{"came back, then removed from the file", func(w *Writer, at func(int) time.Time, ids *[]OutageID) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.AlertSent((*ids)[0], DownAlert)
			w.Record(shop, up, at(2))
		}, list(blog), []string{"shop DNS back told=true"}},
		{"renamed before it was sent", func(w *Writer, at func(int) time.Time, ids *[]OutageID) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.SetMonitors(list(store), renamed("shop", "store"))
			w.AlertSent((*ids)[0], DownAlert)
		}, list(store), []string{"store DNS down told=true"}},
		{"only the second of two", func(w *Writer, at func(int) time.Time, ids *[]OutageID) {
			w.Record(shop, down, at(0))
			w.Record(shop, down, at(1))
			w.Record(shop, up, at(2))
			w.Record(shop, down, at(3))
			w.Record(shop, down, at(4))
			w.AlertSent((*ids)[0], DownAlert)
			w.AlertSent((*ids)[0], RecoveredAlert)
		}, list(shop), []string{"shop DNS down told=false"}},
		{"two over, one recovery sent", func(w *Writer, at func(int) time.Time, ids *[]OutageID) {
			for i := range 2 {
				w.Record(shop, down, at(3*i))
				w.Record(shop, down, at(3*i+1))
				w.Record(shop, up, at(3*i+2))
				w.AlertSent((*ids)[i], DownAlert)
			}
			w.AlertSent((*ids)[0], RecoveredAlert)
		}, list(shop), []string{"shop DNS back told=true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openDB(t, filepath.Join(t.TempDir(), "history.db"))
			base := time.Now()
			at := func(i int) time.Time { return base.Add(time.Duration(i-5) * time.Minute) }
			w, err := db.StartWriter(t.Context(), list(shop))
			if err != nil {
				t.Fatal(err)
			}
			var ids []OutageID
			note := func(ev OutageEvent) {
				if ev.End.IsZero() {
					ids = append(ids, ev.ID)
				} else if !slices.Contains(ids, ev.ID) {
					t.Errorf("an outage ended with an id that never started: %v", ev)
				}
			}
			if err := w.OnOutage(t.Context(), note); err != nil {
				t.Fatal(err)
			}
			tt.do(w, at, &ids)
			if err := w.Stop(t.Context()); err != nil {
				t.Fatal(err)
			}

			w, err = db.StartWriter(t.Context(), tt.list)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Stop(t.Context())
			var got []string
			var last OutageEvent
			if err := w.OnOutage(t.Context(), func(ev OutageEvent) {
				state := "down"
				if !ev.End.IsZero() {
					state = "back"
				}
				got = append(got, fmt.Sprintf("%s %s %s told=%v", ev.Name, ev.Reason, state, ev.DownSent))
				last = ev
			}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("after the restart = %q, want %q", got, tt.want)
			}
			// The end has to carry the same id, or the alerts can't match it.
			if len(got) == 1 && last.End.IsZero() {
				first := last.ID
				w.Record(tt.list[0], up, at(5))
				if last.End.IsZero() || last.ID != first {
					t.Errorf("ended as %+v, want id %v", last, first)
				}
			}
		})
	}
}
