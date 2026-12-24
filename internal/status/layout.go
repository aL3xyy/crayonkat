package status

import (
	"io"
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

// placedCard is a card and its places on the page. The browser knows if the
// page is wide, the server doesn't, so the page gets both.
type placedCard struct {
	card
	Standard, Wide place
}

type place struct {
	N    int    // Which card it is, from 0.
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

// widen makes the rows of the wide layout from the standard ones: two cards
// next to each other that have a row of their own get one together. The route
// keeps its row, because it needs the room for its three boxes.
func widen(rows [][]string) [][]string {
	var wide [][]string
	free := false // The last row has room for one more.
	for _, r := range rows {
		single := len(r) == 1 && r[0] != "path"
		if single && free {
			wide[len(wide)-1] = append(wide[len(wide)-1], r[0])
			free = false
			continue
		}
		wide = append(wide, slices.Clone(r))
		free = single
	}
	return wide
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

// placeCards puts the cards in the order of the standard layout.
func placeCards(standard, wide [][]string) []placedCard {
	var placed []placedCard
	inWide := places(wide)
	for i := range inWide {
		// Always half and half. The cards of Wide stand in two columns, and one
		// that gets taller only moves the ones below it in its own.
		if inWide[i].Mate != "" {
			inWide[i].Span = 3
		}
	}
	for i, p := range places(standard) {
		c, _ := findCard(p.id)
		at := slices.IndexFunc(inWide, func(w cardPlace) bool { return w.id == p.id })
		p.N, inWide[at].N = i, at
		placed = append(placed, placedCard{card: c, Standard: p.place, Wide: inWide[at].place})
	}
	return placed
}

type cardPlace struct {
	id string
	place
}

func places(rows [][]string) []cardPlace {
	var list []cardPlace
	for _, r := range rows {
		all := 0
		for _, id := range r {
			c, _ := findCard(id)
			all += c.Size
		}
		for i, id := range r {
			c, _ := findCard(id)
			p := place{N: len(list), Span: 6 * c.Size / all}
			if len(r) == 2 {
				p.Mate = r[1-i]
			}
			list = append(list, cardPlace{id, p})
		}
	}
	return list
}

// connectionLayout is the rows of both layouts and what a reset makes of
// them, for the script of the page.
type connectionLayout struct {
	Standard, UsualStandard string
	Wide, UsualWide         string
}

// Moved is true once a card is somewhere else than usual. Reset layout only
// works then.
func (l connectionLayout) Moved() bool { return l.Standard != l.UsualStandard }

func newConnectionLayout(standard, wide [][]string) connectionLayout {
	return connectionLayout{
		Standard: joinLayout(standard), UsualStandard: joinLayout(cleanLayout(nil)),
		Wide: joinLayout(wide), UsualWide: joinLayout(widen(standard)),
	}
}

// layout is the rows of the Connection page.
func (m *Menu) layout() [][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cleanLayout(m.saved.Layout)
}

// wideLayout is its rows in the wide layout. They follow the standard ones
// until a card is moved there.
func (m *Menu) wideLayout() [][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saved.Wide == nil {
		return widen(cleanLayout(m.saved.Layout))
	}
	return cleanLayout(m.saved.Wide)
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
	// Wide has the same order now, so it can follow again.
	if next.Wide != nil && joinLayout(next.Wide) == joinLayout(widen(cleanLayout(rows))) {
		next.Wide = nil
	}
	return m.save(next)
}

// ArrangeWide saves the rows of the wide layout. Without any, or with the ones
// it would have anyway, it follows the standard layout again.
func (m *Menu) ArrangeWide(rows [][]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.saved
	next.Wide = nil
	if clean := cleanLayout(rows); len(rows) > 0 && joinLayout(clean) != joinLayout(widen(cleanLayout(next.Layout))) {
		next.Wide = clean
	}
	return m.save(next)
}

// arrange saves where the cards of the Connection page are, in one of its two
// layouts. The answer is the rows Wide has if it follows Standard, which may
// just have changed.
func (a *admin) arrange(w http.ResponseWriter, r *http.Request) {
	save := a.menu.Arrange
	if r.PostFormValue("wide") != "" {
		save = a.menu.ArrangeWide
	}
	var rows [][]string
	if s := r.PostFormValue("rows"); s != "" {
		rows = splitLayout(s)
	}
	if err := save(rows); err != nil {
		slog.Error("save layout", "err", err)
		http.Error(w, "The layout couldn't be saved.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, joinLayout(widen(a.menu.layout())))
}
