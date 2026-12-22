package connection

import (
	"slices"
	"testing"
	"time"
)

func ms(f float64) time.Duration { return time.Duration(f * float64(time.Millisecond)) }

// row is n times the same ping.
func row(n int, p Ping) []Ping { return slices.Repeat([]Ping{p}, n) }

func TestTook(t *testing.T) {
	tests := []struct {
		rtt  time.Duration
		want Ping
	}{
		{ms(24.91), 249},
		{ms(24.96), 250},
		{ms(0.01), 1}, // 0 would mean it wasn't measured.
		{time.Hour, NoNetwork - 1},
	}
	for _, tt := range tests {
		if got := took(tt.rtt); got != tt.want {
			t.Errorf("took(%v) = %d, want %d", tt.rtt, got, tt.want)
		}
	}
}

func TestSum(t *testing.T) {
	tests := []struct {
		name  string
		pings []Ping
		want  Numbers
	}{
		{"nothing", nil, Numbers{}},
		{"only gaps", row(3, NotMeasured), Numbers{}},
		{"one", []Ping{200}, Numbers{Measured: 1, Average: ms(20), Lowest: ms(20), Highest: ms(20)}},
		{"steady", row(4, 800), Numbers{Measured: 4, Average: ms(80), Lowest: ms(80), Highest: ms(80)}},
		{"up and down", []Ping{200, 300, 200}, Numbers{Measured: 3, Average: ms(23.333333), Lowest: ms(20), Highest: ms(30), Jitter: ms(10)}},
		{"a lost ping has no time of its own", []Ping{200, Lost, 300}, Numbers{Measured: 3, Lost: 1, Average: ms(25), Lowest: ms(20), Highest: ms(30), Jitter: ms(10)}},
		// A gap can be an hour of sleep, so the two sides have nothing to do with each other.
		{"a gap isn't a loss or jitter", []Ping{200, 200, NotMeasured, 900, 900}, Numbers{Measured: 4, Average: ms(55), Lowest: ms(20), Highest: ms(90)}},
		{"no network is lost too", []Ping{NoNetwork, Lost}, Numbers{Measured: 2, Lost: 2}},
	}
	for _, tt := range tests {
		got := Sum(tt.pings)
		got.Average = got.Average.Round(time.Microsecond)
		tt.want.Average = tt.want.Average.Round(time.Microsecond)
		if got != tt.want {
			t.Errorf("%s:\n got %+v\nwant %+v", tt.name, got, tt.want)
		}
	}
}

func TestJudge(t *testing.T) {
	// swing goes up and down by the given time, so that's the jitter.
	swing := func(by Ping) (pings []Ping) {
		for range window / 2 {
			pings = append(pings, 200, 200+by)
		}
		return pings
	}
	lost := func(n int) []Ping { return append(row(n, Lost), row(window-n, 200)...) }
	tests := []struct {
		name     string
		pings    []Ping
		answered bool
		want     State
	}{
		{"just started", append(row(window-4, NotMeasured), row(4, 200)...), true, Measuring},
		{"enough to say something", append(row(window-5, NotMeasured), row(5, 200)...), true, Good},
		{"steady", row(window, 800), true, Good},
		{"1 lost", lost(1), true, Good},
		{"2 lost", lost(2), true, Unstable},
		{"3 lost", lost(3), true, Unstable},
		{"4 lost", lost(4), true, Bad},
		{"jitter just under 12", swing(119), true, Good},
		{"jitter of 12", swing(120), true, Unstable},
		{"jitter just under 60", swing(599), true, Unstable},
		{"jitter of 60", swing(600), true, Bad},
		{"stopped answering", row(window, Lost), true, Bad},
		{"never answered", row(window, Lost), false, Silent},
		{"no network now", append(row(window-1, 200), NoNetwork), true, Offline},
		{"no network, seen a second ago", append(row(window-2, 200), NoNetwork, NotMeasured), true, Offline},
		{"network just came back", append(row(window-1, NoNetwork), 200), true, Bad},
		{"after sleep", append(row(window-1, NotMeasured), 200), true, Measuring},
	}
	for _, tt := range tests {
		if got := judge(tt.pings, tt.answered); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestBlame(t *testing.T) {
	tests := []struct {
		name                   string
		router, internet, game State
		want                   Verdict
	}{
		// The table in docs/design/008-connection.md.
		{"all good", Good, Good, Good, Verdict{Fine, Good}},
		{"all bad", Bad, Bad, Bad, Verdict{Home, Bad}},
		{"from the provider on", Good, Bad, Bad, Verdict{Provider, Bad}},
		{"only the game server", Good, Good, Bad, Verdict{GameServer, Bad}},
		{"only the router, it's slow to answer", Bad, Good, Good, Verdict{Fine, Good}},

		{"the internet host has a problem of its own", Good, Bad, Good, Verdict{Fine, Good}},
		{"the game decides how bad it is", Unstable, Bad, Unstable, Verdict{Home, Unstable}},
		{"router and game server, nothing in between", Bad, Good, Unstable, Verdict{GameServer, Unstable}},

		{"no game picked", Good, Good, None, Verdict{Fine, Good}},
		{"no game picked, provider", Good, Unstable, None, Verdict{Provider, Unstable}},
		{"no game picked, home", Bad, Bad, None, Verdict{Home, Bad}},
		{"game server ignores pings", Good, Bad, Silent, Verdict{Provider, Bad}},
		{"game only just picked", Good, Good, Measuring, Verdict{Fine, Good}},

		{"router ignores pings", Silent, Bad, Bad, Verdict{HomeOrProvider, Bad}},
		{"no router, like with a VPN", None, Bad, Bad, Verdict{HomeOrProvider, Bad}},
		{"router ignores pings, all good", Silent, Good, Good, Verdict{Fine, Good}},

		{"no network", Offline, Offline, Offline, Verdict{NoConnection, Offline}},
		{"no network, never had a router", None, Offline, None, Verdict{NoConnection, Offline}},
		{"nothing known yet", Measuring, Measuring, Measuring, Verdict{Unsure, Measuring}},
		{"internet not known yet", Good, Measuring, Bad, Verdict{Unsure, Measuring}},
	}
	for _, tt := range tests {
		if got := blame(tt.router, tt.internet, tt.game); got != tt.want {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestSteady(t *testing.T) {
	unsure, fine := Verdict{}, Verdict{Fine, Good}
	shaky, bad := Verdict{Provider, Unstable}, Verdict{Provider, Bad}
	tests := []struct {
		name     string
		in, want []Verdict
	}{
		{"the first one shows right away", []Verdict{unsure, fine}, []Verdict{unsure, fine}},
		{"4 seconds is too short",
			[]Verdict{fine, bad, bad, bad, bad, fine, bad},
			[]Verdict{fine, fine, fine, fine, fine, fine, fine}},
		{"5 seconds count",
			[]Verdict{fine, bad, bad, bad, bad, bad},
			[]Verdict{fine, fine, fine, fine, fine, bad}},
		// Otherwise a line that keeps changing between two problems would say all is well.
		{"two problems taking turns",
			[]Verdict{fine, bad, shaky, bad, shaky, bad},
			[]Verdict{fine, fine, fine, fine, fine, bad}},
		{"waking up shows right away", []Verdict{bad, unsure, fine}, []Verdict{bad, unsure, fine}},
	}
	for _, tt := range tests {
		var s steady
		for i, v := range tt.in {
			if got := s.next(v); got != tt.want[i] {
				t.Errorf("%s: second %d shows %+v, want %+v", tt.name, i, got, tt.want[i])
			}
		}
	}
}
