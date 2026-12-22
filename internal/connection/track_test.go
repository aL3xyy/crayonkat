package connection

import (
	"slices"
	"testing"
)

func TestTrack(t *testing.T) {
	type put struct {
		second int64
		ping   Ping
	}
	tests := []struct {
		name string
		puts []put
		to   int64
		want []Ping // The seconds up to and including to.
	}{
		{"empty", nil, 100, []Ping{0, 0, 0}},
		{"in order", []put{{98, 1}, {99, 2}, {100, 3}}, 100, []Ping{1, 2, 3}},
		{"this second isn't in yet", []put{{98, 1}, {99, 2}}, 100, []Ping{1, 2, 0}},
		{"a missed second", []put{{98, 1}, {100, 3}}, 100, []Ping{1, 0, 3}},
		// These land on the same places in the ring.
		{"old ones don't come back after a gap", []put{{98, 1}, {99, 2}, {98 + kept, 3}, {100 + kept, 4}}, 100 + kept, []Ping{3, 0, 4}},
		{"after a long sleep", []put{{98, 1}, {99, 2}, {100 + 5*kept, 3}}, 100 + 5*kept, []Ping{0, 0, 3}},
		{"long ago", []put{{98, 1}}, 100 + 5*kept, []Ping{0, 0, 0}},
		{"the clock was set back a little", []put{{99, 1}, {100, 2}, {98, 9}, {101, 3}}, 101, []Ping{1, 2, 3}},
		{"the clock was set back a lot", []put{{5000, 1}, {99, 2}, {100, 3}}, 100, []Ping{0, 2, 3}},
	}
	for _, tt := range tests {
		var tr track
		for _, p := range tt.puts {
			tr.put(p.second, p.ping)
		}
		if got := tr.upTo(tt.to, len(tt.want)); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}
