package game

import (
	"slices"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/servers"
)

func TestFind(t *testing.T) {
	for _, tt := range []struct{ names, want []string }{
		{[]string{"explorer.exe", "VALORANT-Win64-Shipping.exe", "chrome.exe"}, []string{"Valorant"}},
		{[]string{"cod.exe", "cod25-cod.exe", "CS2.exe"}, []string{"CoD", "CS2"}},
		{[]string{"mp23-cod.exe"}, []string{"CoD"}},
		{[]string{"TslGame.exe", "TslGame_BE.exe"}, []string{"PUBG"}},
		{[]string{"RainbowSix_Vulkan.exe"}, []string{"R6 Siege"}},
		{[]string{"RainbowSix.exe", "RainbowSix_BE.exe"}, []string{"R6 Siege"}},
		{[]string{"Marvel-Win64-Shipping.exe"}, []string{"Marvel Rivals"}},
		{[]string{"Discovery.exe"}, []string{"The Finals"}},
		// Launchers, anti-cheats, a campaign and other games.
		{[]string{"RiotClientServices.exe", "vgc.exe", "VALORANT.exe", "FortniteLauncher.exe", "FortniteClient-Win64-Shipping_EAC_EOS.exe", "sp25-cod.exe", "hl2.exe", "steam.exe", "notcs2.exe"}, nil},
	} {
		if got := find(tt.names); !slices.Equal(got, tt.want) {
			t.Errorf("%v: %v, want %v", tt.names, got, tt.want)
		}
	}
}

// A game that's spelled differently in the list would never get a server.
func TestNamesAreInTheList(t *testing.T) {
	list := servers.New(t.TempDir() + "/servers.json").List()
	for program, game := range programs {
		if !slices.ContainsFunc(list, func(s servers.Server) bool { return s.Game == game }) {
			t.Errorf("%s: no servers for %q", program, game)
		}
	}
}
