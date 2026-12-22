package status

import (
	"embed"
	"html/template"
	"strings"
)

// The cat SVGs are drawn by a generator outside this repo and committed as
// they are: one file per cat, each with only the CSS its own animation
// needs, so a page carries one cat and not all of them.
//
//go:embed cat/*.svg
var catFiles embed.FS

// drawing is the cat on every page that has none of its own. It draws something
// and holds it up.
const drawing = "draw"

// gaming is the cat on the Connection page. It's one drawing for every state:
// what's on its screen follows the class of the section around it.
const gaming = "play"

// resting is the cat there while nothing is measured.
const resting = "sleep"

// fusing are the cats on the Net Fusion page. The script there picks what they do.
const fusing = "fusion"

// cats maps each name to its SVG, read once at startup.
var cats = loadCats()

// loadCats reads the SVG of every cat a page can pick. A missing file is a
// build mistake, not something to handle at runtime, so it panics at startup
// the same way template.Must does.
func loadCats() map[string]template.HTML {
	out := make(map[string]template.HTML, 4)
	for _, name := range []string{drawing, gaming, resting, fusing} {
		b, err := catFiles.ReadFile("cat/" + name + ".svg")
		if err != nil {
			panic(err)
		}
		// One group around all of it, for the page to fade the cat in as a whole.
		svg := string(b)
		start, end := strings.Index(svg, "<g"), strings.LastIndex(svg, "</svg>")
		svg = svg[:start] + `<g class="whole">` + svg[start:end] + "</g></svg>"
		// Safe to mark as HTML: these are this package's own files, never
		// anything a visitor or a monitor name can put there.
		out[name] = template.HTML(svg)
	}
	return out
}
