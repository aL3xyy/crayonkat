package status

import (
	"embed"
	"html/template"
)

// The cat SVGs are drawn by a generator outside this repo and committed as
// they are: one file per mood, each with only the CSS its own animation
// needs, so a page carries one cat and not five.
//
//go:embed cat/*.svg
var catFiles embed.FS

// cats maps each mood to its SVG, read once at startup.
var cats = loadCats()

// loadCats reads the SVG of every mood the page can pick. A missing file is a
// build mistake, not something to handle at runtime, so it panics at startup
// the same way template.Must does.
func loadCats() map[string]template.HTML {
	out := make(map[string]template.HTML, len(moodOf))
	for _, mood := range moodOf {
		b, err := catFiles.ReadFile("cat/" + mood + ".svg")
		if err != nil {
			panic(err)
		}
		// Safe to mark as HTML: these are this package's own files, never
		// anything a visitor or a monitor name can put there.
		out[mood] = template.HTML(b)
	}
	return out
}
