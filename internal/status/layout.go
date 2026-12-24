package status

import (
	"io"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// card is one part of the Connection page that can be moved.
type card struct {
	ID, Name string
}

// cards are all of them, in the usual order, each in a row of its own.
var cards = []card{
	{"path", "Route"},
	{"map", "Route map"},
	{"chart", "Ping chart"},
	{"servers", "Game servers"},
	{"best", "Best time to play"},
	{"played", "Games you played"},
	{"outages", "Internet outages"},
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

// A card in a row can have a width behind its name. "chart:62.5,best" gives the
// chart 62.5% of the row and the other one the rest. "chart:50" without a
// second card means it only has the whole row because nobody is next to it, so
// the next card without a neighbour may join it.
const (
	evenSplit            = 50
	leastSplit, topSplit = 10, 90 // The page stops earlier, at 340 pixels, on any screen up to 3400.
)

func splitCard(s string) (id string, split float64) {
	id, after, ok := strings.Cut(s, ":")
	split, err := strconv.ParseFloat(after, 64)
	if !ok || err != nil || !(split >= leastSplit && split <= topSplit) { // NaN is neither.
		return id, 0
	}
	return id, split
}

func withSplit(s string, split float64) string {
	id, _ := splitCard(s)
	if split == evenSplit {
		return id
	}
	return id + ":" + strconv.FormatFloat(split, 'f', -1, 64)
}

// cleanLayout makes rows of one or two cards from whatever was saved. Every
// card is in the result once, so a file from another version can't hide one.
func cleanLayout(saved [][]string) [][]string {
	var rows [][]string
	seen := map[string]bool{}
	add := func(row []string) {
		if id, split := splitCard(row[0]); len(row) == 1 && split > 0 {
			row[0] = id + ":50"
		}
		rows = append(rows, row)
	}
	for _, r := range saved {
		var row []string
		for _, s := range r {
			id, split := splitCard(s)
			if _, ok := findCard(id); !ok || seen[id] {
				continue
			}
			seen[id] = true
			if len(row) == 2 {
				add(row)
				row = nil
			}
			if len(row) == 0 && split > 0 {
				id = s
			}
			row = append(row, id)
		}
		if len(row) > 0 {
			add(row)
		}
	}
	for _, c := range cards {
		if !seen[c.ID] {
			rows = append(rows, []string{c.ID})
		}
	}
	return level(rows)
}

// level gives pairs right below each other the same split. They stand in two
// columns then, and a card can start right below the one above it. The first
// split that isn't even counts.
func level(rows [][]string) [][]string {
	for i := 0; i < len(rows); i++ {
		end, split := i, float64(evenSplit)
		for ; end < len(rows) && len(rows[end]) == 2; end++ {
			if _, own := splitCard(rows[end][0]); own > 0 && split == evenSplit {
				split = own
			}
		}
		for ; i < end; i++ {
			rows[i][0] = withSplit(rows[i][0], split)
		}
	}
	return rows
}

// widen makes the rows of the wide layout from the standard ones: two cards
// next to each other that have a row of their own get one together. The route
// and the map keep theirs, because they need the room.
func widen(rows [][]string) [][]string {
	var wide [][]string
	free := false // The last row has room for one more.
	for _, r := range rows {
		id, _ := splitCard(r[0])
		single := len(r) == 1 && id != "path" && id != "map"
		if single && free {
			first, _ := splitCard(wide[len(wide)-1][0])
			wide[len(wide)-1] = []string{first, id}
			free = false
			continue
		}
		wide = append(wide, slices.Clone(r))
		free = single
	}
	return level(wide)
}

// A layout travels as "path|chart:60,best": rows with | in between, and the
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
	inWide := cardPlaces(wide)
	for i, p := range cardPlaces(standard) {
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

func cardPlaces(rows [][]string) []cardPlace {
	var list []cardPlace
	for _, r := range rows {
		id, split := splitCard(r[0])
		if len(r) == 1 {
			list = append(list, cardPlace{id, place{Span: 6}})
			continue
		}
		if split == 0 {
			split = evenSplit
		}
		// Only until the script of the page sets the exact widths.
		span := min(max(int(math.Round(split*6/100)), 2), 4)
		list = append(list, cardPlace{id, place{Span: span, Mate: r[1]}}, cardPlace{r[1], place{Span: 6 - span, Mate: id}})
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
