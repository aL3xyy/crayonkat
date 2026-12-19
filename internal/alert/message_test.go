package alert

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/probe"
)

var noon = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func down(name string) history.OutageEvent {
	return history.OutageEvent{Name: name, Start: noon.Add(-12 * time.Minute), Reason: probe.ReasonTimeout}
}

func over(name string, told bool) history.OutageEvent {
	ev := down(name)
	ev.End, ev.DownSent = noon, told
	return ev
}

func TestMessage(t *testing.T) {
	var many []history.OutageEvent
	for i := range 12 {
		many = append(many, down(fmt.Sprint("m", i)))
	}
	tests := []struct {
		name string
		due  []history.OutageEvent
		want string
	}{
		{"down", []history.OutageEvent{down("shop")}, "🔴 shop is down since 11:48 (timeout)"},
		{"back", []history.OutageEvent{over("shop", true)}, "🟢 shop is back up after 12 min"},
		{"never told", []history.OutageEvent{over("shop", false)}, "🟡 shop was down for 12 min (timeout), and is back up"},
		{"mixed", []history.OutageEvent{over("shop", true), down("blog"), down("api")},
			"🔴 2 sites are down\nblog is down since 11:48 (timeout)\napi is down since 11:48 (timeout)\n\n🟢 shop is back up after 12 min"},
		{"many", many, "🔴 12 sites are down\n" + func() string {
			var b strings.Builder
			for i := range 10 {
				fmt.Fprintf(&b, "m%d is down since 11:48 (timeout)\n", i)
			}
			return b.String()
		}() + "and 2 more"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Messages{}).about(tt.due, noon); got != tt.want {
				t.Errorf("message =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestOwnMessages(t *testing.T) {
	own := Messages{Down: "Help, {name}! ({reason}, {since})", Up: "{name} again, after {duration}"}
	tests := []struct {
		name string
		own  Messages
		due  []history.OutageEvent
		want string
	}{
		{"down", own, []history.OutageEvent{down("shop")}, "🔴 Help, shop! (timeout, 11:48)"},
		{"back", own, []history.OutageEvent{over("shop", true)}, "🟢 shop again, after 12 min"},
		{"once per site", own, []history.OutageEvent{down("shop"), down("blog")},
			"🔴 2 sites are down\nHelp, shop! (timeout, 11:48)\nHelp, blog! (timeout, 11:48)"},
		{"never told", own, []history.OutageEvent{over("shop", false)}, "🟡 shop was down for 12 min (timeout), and is back up"},
		{"only one is set", Messages{Down: "{name}!"}, []history.OutageEvent{over("shop", true), down("blog")},
			"🔴 blog!\n\n🟢 shop is back up after 12 min"},
		{"a site named like a placeholder", own, []history.OutageEvent{down("{reason}")}, "🔴 Help, {reason}! (timeout, 11:48)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.own.about(tt.due, noon); got != tt.want {
				t.Errorf("message =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestMessagesCheck(t *testing.T) {
	tests := []struct {
		name      string
		m         Messages
		wantField string
		want      string
	}{
		{"empty is the standard text", Messages{}, "", ""},
		{"all placeholders", Messages{"{name} {reason} {since}", "{name} {reason} {since} {duration}"}, "", ""},
		{"as long as allowed", Messages{Down: "{name}" + strings.Repeat("🐈", maxText-6)}, "", ""},
		{"too long", Messages{Down: "{name}" + strings.Repeat("a", maxText-5)}, "down", "200"},
		{"no name", Messages{Up: "It's back"}, "up", "{name}"},
		{"typo", Messages{Down: "{name} {raeson}"}, "down", "{raeson}"},
		{"nobody knows how long yet", Messages{Down: "{name} {duration}"}, "down", "{duration}"},
		{"two lines", Messages{Up: "{name}\nis back"}, "up", "one line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.m.check()
			if tt.wantField == "" {
				if err != nil {
					t.Errorf("check = %v, want it to be fine", err)
				}
				return
			}
			var ie *InvalidError
			if !errors.As(err, &ie) || ie.Field != tt.wantField || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("check = %v, want one about %q with %q", err, tt.wantField, tt.want)
			}
		})
	}
}

// A message that's too long would be refused every time it's tried, and a
// site that's cut off would never be reported: it counts as sent.
func TestMessageFits(t *testing.T) {
	names := []string{strings.Repeat("🐈", 200), strings.Repeat("*", 200), "shop"}
	long := Messages{Down: "{name}" + strings.Repeat("*", maxText-6), Up: "{name}" + strings.Repeat("🐈", maxText-6)}
	for _, m := range []Messages{{}, long, {Down: strings.Repeat("{name}", maxText/6)}} {
		for _, name := range names {
			var due []history.OutageEvent
			for range 20 {
				due = append(due, down(name), over(name, true), over(name, false))
			}
			text := m.about(due, noon)
			if n := len(utf16.Encode([]rune(escape(text)))); n > maxDiscord {
				t.Errorf("message is %d long, Discord allows %d", n, maxDiscord)
			}
			for _, heading := range []string{"🔴 20 sites are down\n", "🟢 20 sites are back up\n", "🟡 20 sites were down for a while\n"} {
				_, after, ok := strings.Cut(text, heading)
				group, _, _ := strings.Cut(after, "\n\n")
				if !ok || strings.HasPrefix(group, "and ") || !strings.Contains(group, " more") {
					t.Errorf("want %q with a few sites and how many more, in\n%s", heading, text)
				}
			}
		}
	}
}
