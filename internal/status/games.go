package status

import (
	"embed"
	"html/template"
	"strings"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

// The logos belong to the makers of the games. They only say which game a
// server is for. Built in, so nobody's browser has to ask another website.
// CS2, Fortnite and Valorant are from simpleicons.org, TF2 and Deadlock (the
// D of its name) from Wikimedia Commons, PUBG and The Finals from simpleicons.org too, and Marvel Rivals is
// the R of dashboardicons.com's. Dota 2 and League of Legends are from
// simpleicons.org as well. Overwatch, EA FC and Apex Legends (the A of its name)
// are from Wikimedia Commons. All of those are public domain there, so they
// need no line in cmd/makenotices. ARC Raiders is its four stripes, drawn again. CoD,
// R6 Siege, Battlefield 6, Delta Force, Escape from Tarkov and Rocket League are
// only their letters.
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

// logoFor is the logo for a monitor's target, empty if it isn't a game server.
func logoFor(target string) template.HTML {
	id, _ := strings.CutPrefix(target, probe.GameScheme)
	s, _ := servers.Known(id)
	return logo(s.Game)
}

// readable is a target for the dashboard. Nobody knows a game server by its ID.
func readable(target string) string {
	if id, ok := strings.CutPrefix(target, probe.GameScheme); ok {
		if s, ok := servers.Known(id); ok {
			return s.Name()
		}
	}
	return target
}
