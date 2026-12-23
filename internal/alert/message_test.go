package alert

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/probe"
)

var noon = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func down(name string) history.OutageEvent {
	return history.OutageEvent{Name: name, Start: noon.Add(-12 * time.Minute), Reason: probe.ReasonTimeout}
}

func over(name string, told bool) history.OutageEvent {
	ev := down(name)
	ev.End, ev.DownSent = noon, told
	return ev
}

func TestMessage(t *testing.T) {
	var many []history.OutageEvent
	for i := range 12 {
		many = append(many, down(fmt.Sprint("m", i)))
	}
	tests := []struct {
		name string
		due  []history.OutageEvent
		want string
	}{
		{"down", []history.OutageEvent{down("shop")}, "🔴 shop has been down since 11:48 (no answer in time)"},
		{"back", []history.OutageEvent{over("shop", true)}, "🟢 shop is back up after 12 min"},
		{"never told", []history.OutageEvent{over("shop", false)}, "🟡 shop was down for 12 min (no answer in time), and is back up"},
		{"mixed", []history.OutageEvent{over("shop", true), down("blog"), down("api")},
			"🔴 2 sites are down\nblog has been down since 11:48 (no answer in time)\napi has been down since 11:48 (no answer in time)\n\n🟢 shop is back up after 12 min"},
		{"many", many, "🔴 12 sites are down\n" + func() string {
			var b strings.Builder
			for i := range 10 {
				fmt.Fprintf(&b, "m%d has been down since 11:48 (no answer in time)\n", i)
			}
			return b.String()
		}() + "and 2 more"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Messages{}).about(Due{Outages: tt.due}, noon); got != tt.want {
				t.Errorf("message =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func certOf(name string, left time.Duration) history.CertEvent {
	return history.CertEvent{Name: name, Expiry: noon.Add(left), Days: 7}
}

func TestCertMessage(t *testing.T) {
	day := 24 * time.Hour
	var many []history.CertEvent
	for range 10 {
		many = append(many, certOf("shop", 6*day))
	}
	tests := []struct {
		name string
		due  Due
		want string
	}{
		{"days left", Due{Certs: []history.CertEvent{certOf("shop", 7*day-time.Hour)}}, "🟠 The certificate for shop expires in 6 days (26 Dec 11:00)"},
		{"hours left", Due{Certs: []history.CertEvent{certOf("shop", 23*time.Hour)}}, "🟠 The certificate for shop expires in 23 h (20 Dec 11:00)"},
		{"too late", Due{Certs: []history.CertEvent{certOf("shop", -time.Hour)}}, "🟠 The certificate for shop expired (11:00)"},
		{"with other news", Due{Outages: []history.OutageEvent{down("blog")}, Certs: []history.CertEvent{certOf("shop", 3*day), certOf("api", 3*day)}},
			"🔴 blog has been down since 11:48 (no answer in time)\n\n🟠 2 certificates expire soon\n" +
				"The certificate for shop expires in 3 days (22 Dec 12:00)\nThe certificate for api expires in 3 days (22 Dec 12:00)"},
		// One certificate often covers many sites, so there's room for them
		// when there's nothing else to say.
		{"many", Due{Certs: many}, "🟠 10 certificates expire soon" +
			strings.Repeat("\nThe certificate for shop expires in 6 days (25 Dec 12:00)", 10)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Messages{}).about(tt.due, noon); got != tt.want {
				t.Errorf("message =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestOwnMessages(t *testing.T) {
	own := Messages{Down: "Help, {name}! ({reason}, {since})", Up: "{name} again, after {duration}"}
	tests := []struct {
		name string
		own  Messages
		due  []history.OutageEvent
		want string
	}{
		{"down", own, []history.OutageEvent{down("shop")}, "🔴 Help, shop! (no answer in time, 11:48)"},
		{"back", own, []history.OutageEvent{over("shop", true)}, "🟢 shop again, after 12 min"},
		{"once per site", own, []history.OutageEvent{down("shop"), down("blog")},
			"🔴 2 sites are down\nHelp, shop! (no answer in time, 11:48)\nHelp, blog! (no answer in time, 11:48)"},
		{"never told", own, []history.OutageEvent{over("shop", false)}, "🟡 shop was down for 12 min (no answer in time), and is back up"},
		{"only one is set", Messages{Down: "{name}!"}, []history.OutageEvent{over("shop", true), down("blog")},
			"🔴 blog!\n\n🟢 shop is back up after 12 min"},
		{"a site named like a placeholder", own, []history.OutageEvent{down("{reason}")}, "🔴 Help, {reason}! (no answer in time, 11:48)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.own.about(Due{Outages: tt.due}, noon); got != tt.want {
				t.Errorf("message =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestMessagesCheck(t *testing.T) {
	tests := []struct {
		name      string
		m         Messages
		wantField string
		want      string
	}{
		{"empty is the standard text", Messages{}, "", ""},
		{"all placeholders", Messages{"{name} {reason} {since}", "{name} {reason} {since} {duration}"}, "", ""},
		{"as long as allowed", Messages{Down: "{name}" + strings.Repeat("🐈", maxText-6)}, "", ""},
		{"too long", Messages{Down: "{name}" + strings.Repeat("a", maxText-5)}, "down", "200"},
		{"no name", Messages{Up: "It's back"}, "up", "{name}"},
		{"typo", Messages{Down: "{name} {raeson}"}, "down", "{raeson}"},
		{"nobody knows how long yet", Messages{Down: "{name} {duration}"}, "down", "{duration}"},
		{"two lines", Messages{Up: "{name}\nis back"}, "up", "one line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.m.check()
			if tt.wantField == "" {
				if err != nil {
					t.Errorf("check = %v, want it to be fine", err)
				}
				return
			}
			var ie *InvalidError
			if !errors.As(err, &ie) || ie.Field != tt.wantField || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("check = %v, want one about %q with %q", err, tt.wantField, tt.want)
			}
		})
	}
}

// A message that's too long would be refused every time it's tried, and a
// site that's cut off would never be reported: it counts as sent.
func TestMessageFits(t *testing.T) {
	names := []string{strings.Repeat("🐈", 200), strings.Repeat("*", 200), "shop"}
	// Every length, so for some of them the lines fill their group up.
	for n := range maxName {
		names = append(names, strings.Repeat("*", n+1))
	}
	long := Messages{Down: "{name}" + strings.Repeat("*", maxText-6), Up: "{name}" + strings.Repeat("🐈", maxText-6)}
	for _, m := range []Messages{{}, long, {Down: strings.Repeat("{name}", maxText/6)}} {
		for _, name := range names {
			var due Due
			for range 20 {
				due.Outages = append(due.Outages, down(name), over(name, true), over(name, false))
				due.Certs = append(due.Certs, certOf(name, 300*24*time.Hour))
			}
			text := m.about(due, noon)
			if n := len(utf16.Encode([]rune(escape(text)))); n > maxDiscord {
				t.Errorf("message is %d long, Discord allows %d", n, maxDiscord)
			}
			for _, heading := range []string{"🔴 20 sites are down\n", "🟢 20 sites are back up\n", "🟡 20 sites were down for a while\n", "🟠 20 certificates expire soon\n"} {
				_, after, ok := strings.Cut(text, heading)
				group, _, _ := strings.Cut(after, "\n\n")
				if !ok || strings.HasPrefix(group, "and ") || !strings.Contains(group, " more") {
					t.Errorf("want %q with a few sites and how many more, in\n%s", heading, text)
				}
			}
		}
	}
}

// The longest text people can save still arrives whole, whatever is filled in.
func TestLongestTextIsNotCut(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local)
	start := now.AddDate(-1, 0, 0) // With the year, the longest way to write it.
	all := "{name}{reason}{since}{duration}"
	text := all + strings.Repeat("x", maxText-len(all)-1) + "!"
	for _, reason := range []probe.Reason{probe.ReasonTimeout, probe.ReasonRefused, probe.ReasonReset, probe.ReasonDNS, probe.ReasonTLS,
		probe.ReasonHTTPStatus, probe.ReasonWrongStatus, probe.ReasonTextMissing, probe.ReasonUnexpectedRedirect, probe.ReasonOther} {
		o := history.OutageEvent{Name: strings.Repeat("n", maxName), Reason: reason, Start: start, End: start.Add(47*time.Hour + 59*time.Minute)}
		if got := fill(text, o, now); !strings.HasSuffix(got, "!") {
			t.Errorf("%s: cut after %d characters", reason, utf8.RuneCountInString(got))
		}
	}
}

// Every group names at least one site, also when names and texts are as big as
// they get. A site nobody hears about still counts as sent.
func TestEveryGroupNamesASite(t *testing.T) {
	name := strings.Repeat("🐈", maxName)
	own := strings.Repeat("{name}", maxText/len("{name}"))
	for _, n := range []int{2, 20, 100, 1000} {
		due := Due{Certs: []history.CertEvent{certOf("shop", 24*time.Hour)}}
		for range n {
			due.Outages = append(due.Outages, down(name), over(name, true), over(name, false))
		}
		text := Messages{Down: own, Up: own}.about(due, noon)
		for group := range strings.SplitSeq(text, "\n\n") {
			if !strings.Contains(group, "🐈") && !strings.Contains(group, "shop") {
				t.Errorf("%d sites, and none is named: %q", n, group)
			}
		}
	}
}
