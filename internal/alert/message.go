package alert

import (
	"fmt"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/words"
)

const (
	// When a whole server goes down, the first few names are enough.
	maxListed = 10
	// Telegram refuses messages over 4,096 characters, and counts some as two.
	maxName, maxMessage = 40, 2000
)

// message writes one text about all of them, at least one. It never contains
// a target, like the status page.
func message(due []history.OutageEvent, now time.Time) string {
	var down, back, over []string
	for _, o := range due {
		name := cut(o.Name, maxName)
		switch {
		case o.End.IsZero():
			down = append(down, fmt.Sprintf("%s is down since %s (%s)", name, words.Clock(o.Start, now, "15:04"), words.Reason(o.Reason)))
		case o.DownSent:
			back = append(back, fmt.Sprintf("%s is back up after %s", name, words.Span(o.End.Sub(o.Start))))
		default:
			// Came back before anyone could be told that it was down.
			over = append(over, fmt.Sprintf("%s was down for %s (%s), and is back up", name, words.Span(o.End.Sub(o.Start)), words.Reason(o.Reason)))
		}
	}
	var parts []string
	for _, g := range []struct {
		icon, title string
		lines       []string
	}{
		{"🔴", "sites are down", down},
		{"🟢", "sites are back up", back},
		{"🟡", "sites were down for a while", over},
	} {
		switch n := len(g.lines); {
		case n == 0:
		case n == 1:
			parts = append(parts, g.icon+" "+g.lines[0])
		case n > maxListed:
			parts = append(parts, fmt.Sprintf("%s %d %s\n%s\nand %d more", g.icon, n, g.title, strings.Join(g.lines[:maxListed], "\n"), n-maxListed))
		default:
			parts = append(parts, fmt.Sprintf("%s %d %s\n%s", g.icon, n, g.title, strings.Join(g.lines, "\n")))
		}
	}
	return cut(strings.Join(parts, "\n\n"), maxMessage)
}

// cut shortens s to n characters.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
