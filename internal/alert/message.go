package alert

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/words"
)

// Messages are the user's own texts, each for one site. An empty one means
// the standard text.
type Messages struct {
	Down string `json:"down,omitzero"`
	Up   string `json:"up,omitzero"`
}

// The standard texts. In every text, {name}, {reason}, {since} and {duration}
// are filled in.
const (
	StandardDown = "{name} has been down since {since} ({reason})"
	StandardUp   = "{name} is back up after {duration}"
	// For a site that came back before anyone could be told it was down.
	bothText = "{name} was down for {duration} ({reason}), and is back up"
)

// certLine writes one line about a certificate. People can't change this one.
func certLine(c history.CertEvent, now time.Time) string {
	name, date := cut(c.Name, maxName), words.Clock(c.Expiry, now, "15:04")
	left := c.Expiry.Sub(now)
	// It can run out while alerts are off or nothing can be sent.
	if left <= 0 {
		return fmt.Sprintf("The certificate for %s expired (%s)", name, date)
	}
	return fmt.Sprintf("The certificate for %s expires in %s (%s)", name, words.Span(left), date)
}

const (
	// When a whole server goes down, the first few names are enough.
	maxListed = 10
	// How long a name, a text and a filled in text can be. A text that has
	// every placeholder once always fits.
	maxName, maxText, maxLine = 40, 200, 256
	// Discord takes 2,000 and Telegram 4,096, counted like size does, and
	// Slack more. The rest is for the empty lines between the groups.
	maxMessage = 1990
	// What the certificates get of that when there's other news too. Their
	// lines are shorter than the ones people can write themselves.
	maxCerts = 330
)

var placeholder = regexp.MustCompile(`\{[^{}]*\}`)

// check returns an InvalidError about the first text that can't be used.
func (m Messages) check() error {
	if err := checkText(m.Down, "{name}", "{reason}", "{since}"); err != nil {
		return &InvalidError{"down", err}
	}
	if err := checkText(m.Up, "{name}", "{reason}", "{since}", "{duration}"); err != nil {
		return &InvalidError{"up", err}
	}
	return nil
}

func checkText(text string, allowed ...string) error {
	if text == "" {
		return nil
	}
	if utf8.RuneCountInString(text) > maxText {
		return fmt.Errorf("this message is too long. Use at most %d characters", maxText)
	}
	if strings.ContainsFunc(text, unicode.IsControl) {
		return errors.New("use only one line of text")
	}
	for _, p := range placeholder.FindAllString(text, -1) {
		if !slices.Contains(allowed, p) {
			return fmt.Errorf("%s doesn't work in this message. You can use %s", p, strings.Join(allowed, ", "))
		}
	}
	if !strings.Contains(text, "{name}") {
		return errors.New("add {name}, so the message says which site it's about")
	}
	return nil
}

// about writes one message about everything that's due, at least one thing. It
// never contains a target, like the status page.
func (m Messages) about(due Due, now time.Time) string {
	down := group{icon: "🔴", title: "sites are down"}
	back := group{icon: "🟢", title: "sites are back up"}
	both := group{icon: "🟡", title: "sites were down for a while"}
	for _, o := range due.Outages {
		switch {
		case o.End.IsZero():
			down.lines = append(down.lines, fill(cmp.Or(m.Down, StandardDown), o, now))
		case o.DownSent:
			back.lines = append(back.lines, fill(cmp.Or(m.Up, StandardUp), o, now))
		default:
			both.lines = append(both.lines, fill(bothText, o, now))
		}
	}
	groups := slices.DeleteFunc([]group{down, back, both}, func(g group) bool { return len(g.lines) == 0 })
	room := maxMessage
	if len(due.Certs) > 0 && len(groups) > 0 {
		room -= maxCerts
	}
	var parts []string
	for _, g := range groups {
		parts = append(parts, g.text(room/len(groups)))
	}
	if len(due.Certs) > 0 {
		certs := group{icon: "🟠", title: "certificates expire soon"}
		for _, c := range due.Certs {
			certs.lines = append(certs.lines, certLine(c, now))
		}
		if len(groups) > 0 {
			room = maxCerts
		}
		parts = append(parts, certs.text(room))
	}
	return strings.Join(parts, "\n\n")
}

// fill puts an outage into a text. It's one pass, so a site that's named like
// a placeholder stays as it is.
func fill(text string, o history.OutageEvent, now time.Time) string {
	return cut(strings.NewReplacer(
		"{name}", cut(o.Name, maxName),
		"{reason}", words.Reason(o.Reason),
		"{since}", words.Clock(o.Start, now, "15:04"),
		"{duration}", words.Span(o.End.Sub(o.Start)),
	).Replace(text), maxLine)
}

// group is the part of a message about sites that had the same happen.
type group struct {
	icon, title string
	lines       []string // One per site.
}

// text leaves out whole sites when there are too many for room, and says how
// many. Cutting the end off could hide that a group is there at all.
func (g group) text(room int) string {
	if len(g.lines) == 1 {
		return g.icon + " " + g.lines[0]
	}
	text := fmt.Sprintf("%s %d %s", g.icon, len(g.lines), g.title)
	more := func(n int) string { return fmt.Sprintf("\nand %d more", n) }
	room -= size(text) + size(more(len(g.lines)))
	for i, line := range g.lines {
		line = "\n" + line
		if room -= size(line); room < 0 || i == maxListed {
			return text + more(len(g.lines)-i)
		}
		text += line
	}
	return text
}

// size is the most that s can count for at Discord or Telegram. Emoji count
// as two there, and so does a character that gets a \ in front.
func size(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			n++
		}
	}
	return n
}

// cut shortens s to n characters.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
