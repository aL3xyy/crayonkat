package status

import (
	"embed"
	"html/template"
	"maps"
	"slices"
	"strings"
)

// The cat SVGs are drawn by a generator outside this repo and committed as
// they are: one file per mood, each with only the CSS its own animation
// needs, so a page carries one cat and not five.
//
//go:embed cat/*.svg
var catFiles embed.FS

// gaming is the cat on the Connection page. It's one drawing for every state:
// what's on its screen follows the class of the section around it.
const gaming = "play"

// fusing are the cats on the Net Fusion page. The script there picks what they do.
const fusing = "fusion"

// cats maps each mood to its SVG, read once at startup.
var cats = loadCats()

// loadCats reads the SVG of every mood the page can pick. A missing file is a
// build mistake, not something to handle at runtime, so it panics at startup
// the same way template.Must does.
func loadCats() map[string]template.HTML {
	out := make(map[string]template.HTML, len(moodOf)+2)
	for _, mood := range append(slices.Collect(maps.Values(moodOf)), gaming, fusing) {
		b, err := catFiles.ReadFile("cat/" + mood + ".svg")
		if err != nil {
			panic(err)
		}
		// One group around all of it, for the page to move the cat as a whole.
		svg := string(b)
		start, end := strings.Index(svg, "<g"), strings.LastIndex(svg, "</svg>")
		svg = svg[:start] + `<g class="rise">` + svg[start:end] + "</g></svg>"
		// Safe to mark as HTML: these are this package's own files, never
		// anything a visitor or a monitor name can put there.
		out[mood] = template.HTML(svg)
	}
	return out
}
