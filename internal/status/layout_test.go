package status

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

const usualLayout = "path|map|chart|servers|best|played|outages"

func TestLayoutIsCleaned(t *testing.T) {
	tests := []struct{ name, saved, want string }{
		{"nothing saved", "", usualLayout},
		{"own order", "chart|best|path|map|servers|outages,played", "chart|best|path|map|servers|outages,played"},
		{"a card this version doesn't have", "chart,future|path|map|servers|best|played|outages", "chart|path|map|servers|best|played|outages"},
		{"a card the file doesn't know", "chart,best|path", "chart,best|path|map|servers|played|outages"},
		{"twice", "chart,chart|path,chart|map|servers|best|played|outages", "chart|path|map|servers|best|played|outages"},
		{"three in a row", "best,played,outages|path|map|chart|servers", "best,played|outages|path|map|chart|servers"},
		{"rubbish", "|,,|<b>", usualLayout},
		{"own widths", "chart:62.5,best|path|map|servers:50|played|outages", "chart:62.5,best|path|map|servers:50|played|outages"},
		{"an even split needs no number", "chart:50,best|path|map|servers|played|outages", "chart,best|path|map|servers|played|outages"},
		{"widths that make no sense", "chart:5,best:70|path:x|map|servers:NaN|played:30|outages", "chart,best|path|map|servers|played:50|outages"},
		{"pairs below each other share their split", "chart,best|servers:60,played|path|map|outages", "chart:60,best|servers:60,played|path|map|outages"},
		{"saved with the detour check, which is part of the map now", "path|map|chart,servers|way:60,best|played|way|outages", "path|map|chart,servers|best|played|outages"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := joinLayout(cleanLayout(splitLayout(tt.saved))); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// The pins and the layout share a file, so saving one must keep the other.
func TestLayoutIsSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "menu.json")
	m := NewMenu(path)
	const own = "best,chart|path|map|servers|played|outages"
	if err := m.Arrange(splitLayout(own)); err != nil {
		t.Fatal(err)
	}
	if err := m.Pin("alerts", false); err != nil {
		t.Fatal(err)
	}
	m = NewMenu(path) // A restart.
	if got := joinLayout(m.layout()); got != own {
		t.Errorf("after a restart: %s", got)
	}
	if err := m.Arrange(nil); err != nil { // Reset.
		t.Fatal(err)
	}
	if got := joinLayout(m.layout()); got != usualLayout {
		t.Errorf("after a reset: %s", got)
	}
	if got := top(NewMenu(path)); got != "connection fusion dns status admin" {
		t.Errorf("the pins changed: %q", got)
	}
	// The usual order isn't saved, so a later version can change it.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "layout") {
		t.Errorf("a reset still saves a layout: %s", data)
	}
}

func TestLayoutNotSaved(t *testing.T) {
	m := NewMenu(filepath.Join(t.TempDir(), "missing", "menu.json"))
	if err := m.Arrange(splitLayout("chart|path")); err == nil {
		t.Fatal("no error for a folder that isn't there")
	}
	if got := joinLayout(m.layout()); got != usualLayout {
		t.Errorf("a layout that wasn't saved still shows: %s", got)
	}
}

func TestLayoutOnThePage(t *testing.T) {
	ms, _, _ := newTestMonitors(t)
	h := Handler(NewStore(nil), Options{Monitors: ms, Alerts: newTestControl(t, ""), Menu: NewMenu(""), Connection: &fakeConnection{status: connection.Status{On: true}}})
	order := func() string {
		var ids []string
		for _, s := range strings.Split(do(h, "GET", "/admin/connection", nil).Body.String(), ` data-part="`)[1:] {
			id, _, _ := strings.Cut(s, `"`)
			ids = append(ids, id)
		}
		return strings.Join(ids, " ")
	}
	if got := order(); got != "path map chart servers best played outages" {
		t.Errorf("at first: %s", got)
	}
	if rec := do(h, "POST", "/admin/connection/layout", url.Values{"rows": {"best,chart|outages|path|map|servers|played"}}); rec.Code != http.StatusOK || rec.Body.String() != "best,chart|outages|path|map|servers,played" {
		t.Fatalf("save = %d, the wide rows are %q", rec.Code, rec.Body)
	}
	if got := order(); got != "best chart outages path map servers played" {
		t.Errorf("after a change: %s", got)
	}
	// Two cards share a row half and half until someone changes it. Not data-by:
	// the tabs of the best time card use that, and look for it above them too.
	if body := do(h, "GET", "/admin/connection", nil).Body.String(); !strings.Contains(body, `data-part="best" data-mate="chart" data-wmate="chart" style="--n:0;--s:3;--wn:0;--ws:3"`) || !strings.Contains(body, `data-part="chart" data-mate="best" data-wmate="best" style="--n:1;--s:3;--wn:1;--ws:3"`) {
		t.Error("the widths are wrong")
	}
	do(h, "POST", "/admin/connection/layout", url.Values{"rows": {"best:33,chart|outages|path|map|servers|played"}})
	if body := do(h, "GET", "/admin/connection", nil).Body.String(); !strings.Contains(body, `--n:0;--s:2;--wn:0;--ws:2"`) || !strings.Contains(body, `--n:1;--s:4;--wn:1;--ws:4"`) {
		t.Error("the widths of the player aren't on the page")
	}
	do(h, "POST", "/admin/connection/layout", url.Values{"rows": {""}})
	if got := order(); got != "path map chart servers best played outages" {
		t.Errorf("after a reset: %s", got)
	}
}

// Cards move by their grip right on the page, there's no edit mode for it.
// Reset layout takes Edit layout's place and only works once a card moved.
func TestLayoutIsMovedOnThePage(t *testing.T) {
	ms, _, _ := newTestMonitors(t)
	h := Handler(NewStore(nil), Options{Monitors: ms, Alerts: newTestControl(t, ""), Menu: NewMenu(""), Connection: &fakeConnection{status: connection.Status{On: true}}})
	page := func() string { return do(h, "GET", "/admin/connection", nil).Body.String() }
	reset := func(body string) string {
		_, after, ok := strings.Cut(body, `id="lay-reset"`)
		if !ok {
			t.Fatal("no Reset layout button")
		}
		tag, _, _ := strings.Cut(after, ">")
		return tag
	}
	body := page()
	for _, gone := range []string{"Edit layout", `id="lay"`, `id="ebar"`, `id="lay-done"`, "editing"} {
		if strings.Contains(body, gone) {
			t.Errorf("still on the page: %s", gone)
		}
	}
	grips := strings.Split(body, `<button type="button" class="part-h`)[1:]
	if len(grips) != len(cards) {
		t.Errorf("%d grips for %d cards", len(grips), len(cards))
	}
	for _, g := range grips {
		if tag, _, _ := strings.Cut(g, ">"); strings.Contains(tag, " hidden") {
			t.Errorf("a hidden grip: %s", tag)
		}
	}
	if !strings.Contains(reset(body), "disabled") {
		t.Error("Reset layout works with the usual layout")
	}
	do(h, "POST", "/admin/connection/layout", url.Values{"rows": {"chart|path|map|servers|best|played|outages"}})
	if strings.Contains(reset(page()), "disabled") {
		t.Error("Reset layout doesn't work after a card moved")
	}
}

// Wide starts from the order of Standard, with two cards in a row where there
// was one. The route has three boxes and keeps its row.
func TestWideRows(t *testing.T) {
	tests := []struct{ name, rows, want string }{
		{"usual", usualLayout, "path|map|chart,servers|best,played|outages"},
		{"own pairs stay", "chart,best|path|map|servers|outages,played", "chart,best|path|map|servers|outages,played"},
		{"only neighbours pair up", "servers|path|map|chart|outages|played|best", "servers|path|map|chart,outages|played,best"},
		{"widths go along", "path|map|chart:60,servers|best|played:50|outages", "path|map|chart:60,servers|best:60,played|outages"},
		{"the route in a pair stays there", "path,outages|chart|servers|best|played", "path,outages|chart,servers|best,played"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := joinLayout(widen(splitLayout(tt.rows))); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// Moving a card in one of them must never move it in the other.
func TestWideHasItsOwnLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "menu.json")
	m := NewMenu(path)
	const own = "chart,servers|path|map|best,played|outages"
	if err := m.ArrangeWide(splitLayout(own)); err != nil {
		t.Fatal(err)
	}
	m = NewMenu(path) // A restart.
	if std, wide := joinLayout(m.layout()), joinLayout(m.wideLayout()); std != usualLayout || wide != own {
		t.Errorf("after a change in Wide: %s and %s", std, wide)
	}
	const std = "outages|path|map|chart|servers|best|played"
	if err := m.Arrange(splitLayout(std)); err != nil {
		t.Fatal(err)
	}
	if got := joinLayout(m.wideLayout()); got != own {
		t.Errorf("a change in Standard moved Wide: %s", got)
	}
	if err := m.ArrangeWide(nil); err != nil { // Reset.
		t.Fatal(err)
	}
	if got := joinLayout(m.wideLayout()); got != "outages|path|map|chart,servers|best,played" {
		t.Errorf("after a reset Wide doesn't follow Standard: %s", got)
	}
	// Standard gets the order Wide already has: from here on Wide follows again.
	if err := m.ArrangeWide(splitLayout(own)); err != nil {
		t.Fatal(err)
	}
	for _, rows := range []string{"chart|servers|path|map|best|played|outages", "outages|chart|servers|path|map|best|played"} {
		if err := m.Arrange(splitLayout(rows)); err != nil {
			t.Fatal(err)
		}
	}
	if got := joinLayout(m.wideLayout()); got != "outages,chart|servers|path|map|best,played" {
		t.Errorf("Wide is stuck at an old layout: %s", got)
	}
	// The rows Wide would have anyway aren't saved, so it goes on following.
	if err := m.ArrangeWide(m.wideLayout()); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || strings.Contains(string(data), "layout_wide") {
		t.Errorf("saved for nothing: %s %v", data, err)
	}
}
