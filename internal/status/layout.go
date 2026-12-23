package status

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"
)

// card is one part of the Connection page that can be moved.
type card struct {
	ID, Name string
	Size     int // How much of a row it wants next to another card.
}

// cards are all of them, in the usual order, each in a row of its own.
var cards = []card{
	{"path", "Route", 2},
	{"chart", "Ping chart", 2},
	{"servers", "Game servers", 2},
	{"way", "Detour check", 1},
	{"best", "Best time to play", 1},
	{"played", "Games you played", 2},
	{"outages", "Internet outages", 1},
}

// placedCard is a card at its place on the page.
type placedCard struct {
	card
	Span int    // Of the six columns of the page.
	Mate string // The card next to it, "" if it has the row for itself.
}

func findCard(id string) (card, bool) {
	i := slices.IndexFunc(cards, func(c card) bool { return c.ID == id })
	if i < 0 {
		return card{}, false
	}
	return cards[i], true
}

// cleanLayout makes rows of one or two cards from whatever was saved. Every
// card is in the result once, so a file from another version can't hide one.
func cleanLayout(saved [][]string) [][]string {
	var rows [][]string
	seen := map[string]bool{}
	for _, r := range saved {
		var row []string
		for _, id := range r {
			if _, ok := findCard(id); !ok || seen[id] {
				continue
			}
			seen[id] = true
			if len(row) == 2 {
				rows, row = append(rows, row), nil
			}
			row = append(row, id)
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	for _, c := range cards {
		if !seen[c.ID] {
			rows = append(rows, []string{c.ID})
		}
	}
	return rows
}

// A layout travels as "path|chart,best": rows with | in between, and the
// cards in them with a comma.
func splitLayout(s string) [][]string {
	var rows [][]string
	for r := range strings.SplitSeq(s, "|") {
		rows = append(rows, strings.Split(r, ","))
	}
	return rows
}

func joinLayout(rows [][]string) string {
	list := make([]string, len(rows))
	for i, r := range rows {
		list[i] = strings.Join(r, ",")
	}
	return strings.Join(list, "|")
}

func placeCards(rows [][]string) []placedCard {
	var placed []placedCard
	for _, r := range rows {
		all := 0
		for _, id := range r {
			c, _ := findCard(id)
			all += c.Size
		}
		for i, id := range r {
			c, _ := findCard(id)
			p := placedCard{card: c, Span: 6 * c.Size / all}
			if len(r) == 2 {
				p.Mate = r[1-i]
			}
			placed = append(placed, p)
		}
	}
	return placed
}

// Layout and UsualLayout are for the script of the page.
func (p connectionPage) Layout() string {
	var s strings.Builder
	for i, c := range p.Cards {
		switch {
		case i == 0:
		case c.Mate != "" && c.Mate == p.Cards[i-1].ID:
			s.WriteByte(',')
		default:
			s.WriteByte('|')
		}
		s.WriteString(c.ID)
	}
	return s.String()
}

func (connectionPage) UsualLayout() string { return joinLayout(cleanLayout(nil)) }

// Moved is true once a card is somewhere else than usual. Reset layout only
// works then.
func (p connectionPage) Moved() bool { return p.Layout() != p.UsualLayout() }

// layout is the rows of the Connection page.
func (m *Menu) layout() [][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cleanLayout(m.saved.Layout)
}

// Arrange saves the rows of the Connection page. The usual ones are saved as
// nothing, so they can still change in a later version.
func (m *Menu) Arrange(rows [][]string) error {
	rows = cleanLayout(rows)
	if joinLayout(rows) == joinLayout(cleanLayout(nil)) {
		rows = nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.saved
	next.Layout = rows
	return m.save(next)
}

// arrange saves where the cards of the Connection page are.
func (a *admin) arrange(w http.ResponseWriter, r *http.Request) {
	if err := a.menu.Arrange(splitLayout(r.PostFormValue("rows"))); err != nil {
		slog.Error("save layout", "err", err)
		http.Error(w, "The layout couldn't be saved.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
