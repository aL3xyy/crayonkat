package status

// question is one of the common questions in the settings. Why is the reason
// it works that way, and every one has it: an answer without it only makes
// people wonder.
type question struct{ Ask, Answer, Why string }

type questionGroup struct {
	Name      string
	Questions []question
}

// questions leaves out what isn't there: the Connection page and DNS only work
// on Windows, and without a window there's nothing to close. The answers have
// to stay true, so a change to one of these features belongs in here too.
func questions(windows, window bool) []questionGroup {
	var groups []questionGroup
	if windows {
		groups = append(groups, questionGroup{"Games and connection", []question{
			{"Why does my game show a different ping?",
				"CrayonKat pings a server in or near the city you choose, but your match runs on another server. Game traffic can also take a different route than a ping, so a difference of a few milliseconds is normal. Use CrayonKat to see whether your connection is steady.",
				"CrayonKat can't show the number from your game, because games usually don't share it with other programs. Reading it would mean looking inside the game, which anti-cheat software can mistake for cheating. The addresses of match servers usually aren't public either."},
			{"Does CrayonKat affect my ping in games?",
				"Monitoring only sends about one small ping per second to each place it measures. Some features can affect your ping: Net Fusion, the traffic modes on the DNS page and the checkup. Net Fusion pauses when a supported game starts. Don't run a checkup during a match.",
				"The pings are small so that measuring your connection doesn't slow it down. The checkup can fill your connection on purpose, because this is how it finds out whether downloads and uploads slow your games."},
			{"How does CrayonKat detect my game?",
				"It reads the names of the running programs every 5 seconds, like Task Manager does. It never opens your game or reads its memory. To stop this, turn off \"Detect games automatically\" on the Connection page. Net Fusion still does it while it is on, because it has to pause for your game.",
				"The name is enough to know which game is running. CrayonKat stays out of the game itself, because anti-cheat software can react to programs that look inside."},
			{"Can CrayonKat get me banned by anti-cheat?",
				"CrayonKat only reads the name of your running game. It never opens the game, reads its memory or changes its files. No game company has approved CrayonKat, and each one sets its own rules, so nobody can guarantee this for every game. Net Fusion and the traffic modes on the DNS page, except Local proxy, use a virtual network adapter, like VPN apps do. If your game doesn't allow VPNs, turn them off before you play.",
				"Anti-cheat software looks for programs that read or change a game. This is why CrayonKat measures your connection only from the outside, even though it can't show the numbers from inside your game."},
			{"What does \"under load\" mean?",
				"A large download or upload on this PC is likely slowing down your connection. Games may lag until it finishes or you pause it.",
				"When a connection is full, everything else has to wait in line, including your game. CrayonKat shows this separately so that you don't look for the problem at your provider."},
			{"Does a different DNS server lower my ping?",
				"No. A faster DNS server can help websites open sooner, but it doesn't change your ping in games.",
				"DNS only finds the address behind a name like example.com. Once your game knows the address of its server, it no longer needs DNS."},
		}})
	}
	groups = append(groups, questionGroup{"Monitoring and alerts", []question{
		{"When does CrayonKat send an alert?",
			"After two failed checks in a row, and again when the site is back. You also receive an alert 14, 7, 3 and 1 days before a site's certificate expires. Alerts need a channel, which you set up on the Alerts page.",
			"A single failed check is often only a short interruption. Waiting for the second one avoids many false alarms. Certificate alerts come early so that there is time to renew the certificate."},
		{"What does \"No internet\" mean?",
			"Your own connection stopped working, so CrayonKat couldn't check your sites. This time doesn't count against their uptime, and no alert is sent for it.",
			"Otherwise all your sites would look down whenever your own internet fails, and the history would show outages that never happened."},
	}})
	app := questionGroup{Name: "The app"}
	if window {
		app.Questions = append(app.Questions, question{"Does monitoring continue when I close the window?",
			"Yes, while \"Keep running when closed\" is on under General. The CrayonKat icon stays next to the clock. To quit, right-click it and choose Quit. Nothing is checked while your PC is off or asleep.",
			"CrayonKat can only notice an outage while it is running. If closing the window stopped it, you could miss an alert without knowing."})
	}
	if windows {
		app.Questions = append(app.Questions, question{"Why does Windows ask for permission?",
			"CrayonKat only needs admin rights when you change or clear your DNS, use a traffic mode or start Net Fusion. If Windows asks about CrayonKat at any other time, choose No.",
			"Windows protects its network settings, so changing them needs your permission. CrayonKat asks when it needs these rights instead of always having them, which is safer for your PC."})
	}
	app.Questions = append(app.Questions, question{"Where is my data stored?",
		"Your monitors, history and settings are stored on the computer CrayonKat runs on. CrayonKat doesn't collect usage data. Alerts are only sent to the channel you set up.",
		"This information can say a lot about you, so it belongs to you. CrayonKat works without an account and without a server of ours."})
	return append(groups, app)
}
