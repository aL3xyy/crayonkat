// Package game finds out which of the games we know is running, only by the
// names of the running programs. It never opens a game, reads its memory or
// touches its files. An anti-cheat has no reason to mind.
package game

import (
	"regexp"
	"slices"
	"strings"
)

// programs are the names games run under, in lower case. The launchers and
// anti-cheats next to them have others.
var programs = map[string]string{
	"valorant-win64-shipping.exe":       "Valorant",
	"cs2.exe":                           "CS2",
	"deadlock.exe":                      "Deadlock",
	"project8.exe":                      "Deadlock", // Its name before the release.
	"fortniteclient-win64-shipping.exe": "Fortnite",
	// The old hl2.exe isn't here: dozens of other games are called that.
	"tf_win64.exe": "TF2",
	"cod.exe":      "CoD",
	"tslgame.exe":  "PUBG",
	// Siege has had one program for each way to draw.
	"rainbowsix.exe":            "R6 Siege",
	"rainbowsix_vulkan.exe":     "R6 Siege",
	"rainbowsix_dx11.exe":       "R6 Siege",
	"marvel-win64-shipping.exe": "Marvel Rivals",
	"discovery.exe":             "The Finals", // Really its name.
	"dota2.exe":                 "Dota 2",
	// The client is the menu, and every match is a program of its own. Without the
	// client, Net Fusion would switch when a match starts and cut its connection.
	"leagueclientux.exe":                  "League of Legends",
	"league of legends.exe":               "League of Legends",
	"rocketleague.exe":                    "Rocket League",
	"bf6.exe":                             "Battlefield 6",
	"deltaforceclient-win64-shipping.exe": "Delta Force",
	"pioneergame.exe":                     "ARC Raiders", // Its working title.
	"escapefromtarkov.exe":                "Escape from Tarkov",
	"overwatch.exe":                       "Overwatch",
	"r5apex.exe":                          "Apex Legends",
	"r5apex_dx12.exe":                     "Apex Legends",
}

// newerCoD is a Call of Duty of one year, like cod25-cod.exe. The ones with sp
// are the campaign, which you play alone.
var newerCoD = regexp.MustCompile(`^(cod|mp)\d\d-cod\.exe$`)

// eaFC is EA FC of one year, like fc26.exe, or its trial.
var eaFC = regexp.MustCompile(`^fc\d\d(_trial)?\.exe$`)

// Running returns the games that run now, by their names in our server list.
func Running() ([]string, error) {
	names, err := programNames()
	if err != nil {
		return nil, err
	}
	return find(names), nil
}

func find(names []string) []string {
	var games []string
	for _, name := range names {
		name = strings.ToLower(name)
		game := programs[name]
		if game == "" && newerCoD.MatchString(name) {
			game = "CoD"
		}
		if eaFC.MatchString(name) {
			game = "EA FC"
		}
		if game != "" && !slices.Contains(games, game) {
			games = append(games, game)
		}
	}
	return games
}
