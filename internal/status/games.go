package status

import (
	"embed"
	"html/template"
	"strings"
)

// The logos belong to the makers of the games. They only say which game a
// server is for. Built in, so nobody's browser has to ask another website.
// CS2, Fortnite and Valorant are from simpleicons.org, TF2 and Deadlock (the
// D of its name) from Wikimedia Commons. CoD's is only its letters.
//
//go:embed games/*.svg
var gameFiles embed.FS

var logos = loadLogos()

func loadLogos() map[string]template.HTML {
	files, err := gameFiles.ReadDir("games")
	if err != nil {
		panic(err)
	}
	out := make(map[string]template.HTML, len(files))
	for _, f := range files {
		b, err := gameFiles.ReadFile("games/" + f.Name())
		if err != nil {
			panic(err)
		}
		// Safe to mark as HTML, like the cats: this package's own files.
		out[strings.TrimSuffix(f.Name(), ".svg")] = template.HTML(b)
	}
	return out
}

// logo is empty for a game without one.
func logo(game string) template.HTML {
	return logos[strings.ToLower(game)]
}
