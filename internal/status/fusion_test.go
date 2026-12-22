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
		s           fusion.Status
		color, head string
	}{
		{fusion.Status{}, "waiting", "only works on Windows"},
		{fusion.Status{Supported: true, State: fusion.Off, Links: two[:1]}, "waiting", "Add a second"},
		{fusion.Status{Supported: true, State: fusion.Off, Links: two}, "waiting", "all your internet"},
		{fusion.Status{Supported: true, State: fusion.Asking, Links: two}, "waiting", "your OK"},
		{fusion.Status{Supported: true, State: fusion.On, Links: two}, "up", "2 connections"},
		{fusion.Status{Supported: true, State: fusion.On, Links: two[:1]}, "degraded", "one connection"},
		{fusion.Status{Supported: true, State: fusion.Paused, Game: "CS2", Links: two}, "waiting", "CS2"},
	} {
		color, head, _ := fusionText(c.s)
		if color != c.color || !strings.Contains(head, c.head) {
			t.Errorf("%s with %d: %s %q, want %s with %q", c.s.State, len(c.s.Links), color, head, c.color, c.head)
		}
	}
}

func TestFusionTestResult(t *testing.T) {
	now := time.Now()
	alone := []fusion.Measured{{Name: "WiFi", Mbps: 80}, {Name: "Phone", Mbps: 40}}
	v := toFusionTest(fusion.Test{At: now, Alone: alone, Together: 112, Used: 90_000_000}, 2, now)
	if !v.Done || v.Before != 80 || v.Name != "WiFi" || v.After != 112 || v.Times != "1.4" || !strings.Contains(v.About, "90 MB") || !strings.Contains(v.About, "would") {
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
