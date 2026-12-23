package status

import (
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/fusion"
)

func TestFusionHeadline(t *testing.T) {
	two := []fusion.Link{{Name: "WiFi", Works: true}, {Name: "Phone", Works: true}}
	for _, c := range []struct {
		s    fusion.Status
		head string
	}{
		{fusion.Status{}, "only works on Windows"},
		{fusion.Status{Supported: true, State: fusion.Off, Links: two[:1]}, "Add a second"},
		{fusion.Status{Supported: true, State: fusion.Off, Links: two}, "all your connections"},
		{fusion.Status{Supported: true, State: fusion.Asking, Links: two}, "needs your permission"},
		{fusion.Status{Supported: true, State: fusion.On, Links: two}, "2 connections"},
		{fusion.Status{Supported: true, State: fusion.On, Links: two[:1]}, "one connection"},
		{fusion.Status{Supported: true, State: fusion.Paused, Game: "CS2", Links: two}, "CS2"},
	} {
		head, _ := fusionText(c.s)
		if !strings.Contains(head, c.head) {
			t.Errorf("%s with %d: %q, want %q", c.s.State, len(c.s.Links), head, c.head)
		}
	}
	// What it's good for, before it's on.
	for _, links := range [][]fusion.Link{two[:1], two} {
		if _, note := fusionText(fusion.Status{Supported: true, State: fusion.Off, Links: links}); !strings.Contains(note, "download speed") {
			t.Errorf("off with %d doesn't mention the download speed: %q", len(links), note)
		}
	}
}

func TestFusionTestResult(t *testing.T) {
	now := time.Now()
	alone := []fusion.Measured{{Name: "WiFi", Mbps: 80}, {Name: "Phone", Mbps: 40}}
	v := toFusionTest(fusion.Test{At: now, Alone: alone, Together: 112, Used: 90_000_000}, 2, now)
	if !v.Done || v.Before != 80 || v.Name != "WiFi" || v.After != 112 || v.Times != "1.4" || !strings.Contains(v.About, "90 MB") || !strings.Contains(v.About, "as if") {
		t.Errorf("got %+v", v)
	}
	// Not faster has to say so, not round up to a win.
	if v := toFusionTest(fusion.Test{At: now, Alone: alone, Together: 83}, 2, now); v.Times != "" {
		t.Errorf("83 after 80 is %q times as fast", v.Times)
	}
}

func TestFusionSays(t *testing.T) {
	if got := fusionSays(fusion.ErrVPN); !strings.HasPrefix(got, "A VPN") || !strings.HasSuffix(got, "Start.") {
		t.Errorf("got %q", got)
	}
}

func TestFusionTestBreak(t *testing.T) {
	now := time.Date(2026, 12, 22, 19, 48, 16, 0, time.Local)
	broke := fusion.Test{At: now, Alone: []fusion.Measured{{Name: "WiFi", Mbps: 80}}, Together: 80, Err: "Refused.", Again: now.Add(43 * time.Minute)}
	if v := toFusionTest(broke, 2, now); v.Again != "20:32" || !v.Done || !strings.Contains(v.Err, "20:32") {
		t.Errorf("got %+v", v)
	}
	if v := toFusionTest(broke, 2, now.Add(time.Hour)); v.Again != "" {
		t.Errorf("still waits: %+v", v)
	}
}

func TestFusionNote(t *testing.T) {
	home := fusion.Link{Name: "Ethernet", Kind: "ethernet", Works: true, Gateway: "192.168.1.1"}
	phone := fusion.Link{Name: "WiFi", Kind: "phone", Works: true, Gateway: "172.20.10.1"}
	wifi := fusion.Link{Name: "WiFi", Kind: "wifi", Works: true, Gateway: "192.168.1.1"}
	dead := fusion.Link{Name: "WiFi", Kind: "phone"}
	both := []fusion.Measured{{Name: "Ethernet", Kind: "ethernet", Mbps: 300, Up: 200}, {Name: "WiFi", Kind: "phone", Mbps: 40, Up: 8}}
	for _, c := range []struct {
		name  string
		links []fusion.Link
		alone []fusion.Measured
		want  string
	}{
		{"never tested", []fusion.Link{home, phone}, nil, "Test my speed"},
		{"tested", []fusion.Link{home, phone}, both, ""},
		{"the phone is new", []fusion.Link{home, phone}, both[:1], "Test my speed"},
		{"another one had that name", []fusion.Link{home, wifi}, both, "same router"},
		{"two share a line and there's a phone", []fusion.Link{home, {Name: "WiFi 2", Kind: "wifi", Works: true, Gateway: "192.168.1.1"}, phone}, nil, "Test my speed"},
		{"only one works", []fusion.Link{home, dead}, nil, ""},
		{"the one on the same router is dead", []fusion.Link{home, {Name: "WiFi 2", Kind: "wifi", Gateway: "192.168.1.1"}, phone}, nil, "Test my speed"},
	} {
		got := fusionNote(fusion.Status{Supported: true, Links: c.links, Test: fusion.Test{Alone: c.alone}})
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
