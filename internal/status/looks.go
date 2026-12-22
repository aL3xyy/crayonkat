package status

// The themes and colors people can pick in the settings. The browser keeps
// what they picked, like light and dark, so nobody else's page changes.

// look is a theme. Its colors are in base.html, under [data-look=ID].
type look struct{ ID, Name string }

var looks = []look{ // The first one is what everybody starts with.
	{"crayon", "CrayonKat"},
	{"midnight", "Midnight"},
	{"sakura", "Sakura"},
	{"sunset", "Sunset"},
	{"forest", "Forest"},
	{"grape", "Grape"},
}

// swatch is a color for buttons and tabs.
type swatch struct{ Name, Hex string }

var colors = []swatch{
	{"Lime", "#b5f23d"},
	{"Mint", "#3dd6a3"},
	{"Cyan", "#3dc8f2"},
	{"Blue", "#5b8dff"},
	{"Purple", "#a57bff"},
	{"Pink", "#ff7ac0"},
	{"Orange", "#ff9a3d"},
	{"Yellow", "#ffd43d"},
}
