package riot

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/servers"
)

// Every Valorant city needs a region, or its problems would never show up.
func TestEveryCityHasARegion(t *testing.T) {
	n := 0
	for _, s := range servers.New("").List() {
		if s.Game != "Valorant" {
			continue
		}
		n++
		if regionOf[s.ID] == "" {
			t.Errorf("%s has no region", s.ID)
		}
	}
	if n != len(regionOf) {
		t.Errorf("%d cities in the list, %d with a region", n, len(regionOf))
	}
	for name, id := range cities {
		if id != "" && regionOf[id] == "" {
			t.Errorf("%s: no server %s", name, id)
		}
	}
}

// eu.json is what Riot really sent on 2026-12-22, with fewer languages.
func TestReadReal(t *testing.T) {
	data, err := os.ReadFile("testdata/eu.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := read(data, "eu", time.Now())
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if n := got[0]; n.Title != oneCity || !strings.Contains(n.Text, "Dubai") || n.Level != Info || n.Since.IsZero() || n.Region != "eu" {
		t.Errorf("got %+v", n)
	}
	if elsewhere(got[0], []string{"valorant-dubai"}) || !elsewhere(got[0], []string{"valorant-frankfurt"}) || !elsewhere(got[1], []string{"valorant-dubai"}) {
		t.Error("shown for the wrong city")
	}
}

func TestRead(t *testing.T) {
	const names = `"titles":[{"locale":"de_DE","content":"Wartung"},{"locale":"en_US","content":"T"}]`
	entry := func(more string) string {
		return `{"id":1,"created_at":"2026-12-22T10:00:00Z",` + names + `,` + more + `}`
	}
	file := func(maintenances, incidents string) string {
		return `{"maintenances":[` + maintenances + `],"incidents":[` + incidents + `]}`
	}
	tests := []struct {
		name, data string
		want       []Notice
		wantErr    bool
	}{
		{name: "all fine", data: file("", "")},
		{name: "critical", data: file("", entry(`"platforms":["windows"],"incident_severity":"critical"`)), want: []Notice{{Level: Critical}}},
		{name: "newest text wins", data: file("", entry(`"platforms":["windows"],"updates":[
			{"created_at":"2026-12-22T12:00:00Z","publish":true,"translations":[{"locale":"en_US","content":"new"}]},
			{"created_at":"2026-12-22T13:00:00Z","publish":false,"translations":[{"locale":"en_US","content":"draft"}]},
			{"created_at":"2026-12-22T11:00:00Z","publish":true,"translations":[{"locale":"en_US","content":"old"}]}]`)), want: []Notice{{Text: "new"}}},
		{name: "consoles only", data: file("", entry(`"platforms":["ps5","xbox"]`))},
		{name: "over", data: file("", entry(`"platforms":["windows"],"archive_at":"2026-12-22T11:00:00Z"`))},
		{name: "planned", data: file(entry(`"platforms":["windows"],"maintenance_status":"scheduled"`), ""), want: []Notice{{Planned: true}}},
		{name: "maintenance now", data: file(entry(`"platforms":["windows"],"maintenance_status":"in_progress"`), ""), want: []Notice{{}}},
		{name: "maintenance done", data: file(entry(`"platforms":["windows"],"maintenance_status":"complete"`), "")},
		// If Riot changes the file, that mustn't look like "all fine".
		{name: "another file", data: `{"status":"ok"}`, wantErr: true},
		{name: "new names inside", data: file("", `{"id":1,"created_at":"2026-12-22T10:00:00Z","names":["T"],"platforms":["windows"]}`), wantErr: true},
		{name: "no id", data: file("", `{"created_at":"2026-12-22T10:00:00Z",`+names+`,"platforms":["windows"]}`), wantErr: true},
		{name: "new word for a PC", data: file("", entry(`"platforms":["pc"]`)), want: []Notice{{}}},
		{name: "a web page", data: `<html>`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := read([]byte(tt.data), "eu", time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC))
			if (err != nil) != tt.wantErr || len(got) != len(tt.want) {
				t.Fatalf("got %+v, %v", got, err)
			}
			for i, w := range tt.want {
				if g := got[i]; g.Title != "T" || g.Text != w.Text || g.Level != w.Level || g.Planned != w.Planned || g.Since.IsZero() != w.Planned {
					t.Errorf("got %+v, want %+v", g, w)
				}
			}
		})
	}
}

func TestElsewhere(t *testing.T) {
	const text = "This location is currently unavailable: "
	tests := []struct {
		places, added string
		want          bool
	}{
		{"Dubai", "valorant-dubai", false},
		{"Dubai", "valorant-paris", true},
		{"Atlanta, São Paulo", "valorant-saopaulo", false},
		{"Paris and Madrid.", "valorant-madrid", false},
		{"Paris and Madrid.", "valorant-london", true},
		{"Atlanta, Virginia", "valorant-virginia", false}, // A name we don't know.
		{"", "valorant-paris", false},
	}
	for _, tt := range tests {
		if got := elsewhere(Notice{only: placesIn(text + tt.places)}, []string{tt.added}); got != tt.want {
			t.Errorf("%q for %s: hidden %v", tt.places, tt.added, got)
		}
	}
}

func TestNotices(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var asked atomic.Int64
		var broken atomic.Bool
		s := New(t.Context())
		s.get = func(context.Context, string) ([]byte, error) {
			asked.Add(1)
			time.Sleep(time.Second)
			if broken.Load() {
				return nil, errors.New("no answer")
			}
			return []byte(`{"maintenances":[],"incidents":[
				{"id":1,"created_at":"2026-12-22T10:00:00Z","titles":[{"locale":"en_US","content":"Chat"}],"platforms":["windows"],"incident_severity":"info"},
				{"id":2,"created_at":"2026-12-22T10:00:00Z","titles":[{"locale":"en_US","content":"Login"}],"platforms":["windows"],"incident_severity":"critical"}]}`), nil
		}
		// look is an open page: it asks every second.
		look := func(d time.Duration, ids ...string) (list []Notice) {
			for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Second) {
				list = s.Notices(ids)
			}
			return list
		}
		if got := look(time.Minute, "cs2-bom2"); len(got) != 0 || asked.Load() != 0 {
			t.Fatal("asked Riot about CS2")
		}
		// Two cities in one region and one in another: two requests, and the
		// same problems only once.
		got := look(4*time.Minute, "valorant-mumbai", "valorant-tokyo", "valorant-paris")
		if len(got) != 2 || got[0].Title != "Login" || asked.Load() != 2 {
			t.Fatalf("got %+v after %d requests", got, asked.Load())
		}
		time.Sleep(time.Hour) // Nobody looks, like during a game.
		if n := asked.Load(); n != 2 {
			t.Errorf("%d requests without anyone looking", n-2)
		}
		if got := s.Notices([]string{"valorant-mumbai"}); len(got) != 0 {
			t.Error("shows what Riot said an hour ago")
		}
		look(10*time.Second, "valorant-mumbai")
		broken.Store(true)
		if got := look(14*time.Minute, "valorant-mumbai"); len(got) != 2 {
			t.Error("one failure and it's gone")
		}
		if got := look(5*time.Minute, "valorant-mumbai"); len(got) != 0 {
			t.Error("still there after 15 minutes without an answer")
		}
		if n := asked.Load(); n > 20 {
			t.Errorf("%d requests", n)
		}
		time.Sleep(time.Minute)
	})
}
