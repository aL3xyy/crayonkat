package alert

import (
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
			if got := message(tt.due, noon); got != tt.want {
				t.Errorf("message =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// Telegram would refuse a message that's too long, every time it's tried.
func TestMessageFits(t *testing.T) {
	var due []history.OutageEvent
	for range 100 {
		name := strings.Repeat("🐈", 200)
		due = append(due, down(name), over(name, true), over(name, false))
	}
	if n := len(utf16.Encode([]rune(message(due, noon)))); n > 4096 {
		t.Errorf("message is %d long, Telegram allows 4096", n)
	}
}
