package status

import (
	"strings"
	"testing"
)

// An answer about something that isn't there would only confuse people.
func TestQuestions(t *testing.T) {
	all := func(windows, window bool) string {
		var b strings.Builder
		for _, g := range questions(windows, window) {
			if g.Name == "" || len(g.Questions) == 0 {
				t.Errorf("windows %v, window %v: empty group %q", windows, window, g.Name)
			}
			for _, q := range g.Questions {
				if !strings.HasSuffix(q.Ask, "?") || !strings.HasSuffix(q.Answer, ".") || !strings.HasSuffix(q.Why, ".") {
					t.Errorf("not a question with an answer and a reason: %+v", q)
				}
				b.WriteString(q.Ask + q.Answer + q.Why)
			}
		}
		return b.String()
	}
	for _, test := range []struct {
		name            string
		windows, window bool
		ping, closing   bool
	}{
		{"the Windows app", true, true, true, true},
		{"Windows in a browser", true, false, true, false},
		{"Linux", false, false, false, false},
	} {
		got := all(test.windows, test.window)
		if strings.Contains(got, "different ping") != test.ping {
			t.Errorf("%s: ping in games = %v", test.name, !test.ping)
		}
		if strings.Contains(got, "get me banned") != test.ping {
			t.Errorf("%s: bans = %v", test.name, !test.ping)
		}
		if strings.Contains(got, "Keep running when closed") != test.closing {
			t.Errorf("%s: closing the window = %v", test.name, !test.closing)
		}
		if !strings.Contains(got, "two failed checks in a row") || !strings.Contains(got, "certificate") {
			t.Errorf("%s: nothing about alerts", test.name)
		}
	}
}
