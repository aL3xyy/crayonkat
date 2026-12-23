package connection

import (
	"net/netip"
	"slices"
	"testing"
)

func TestHosts(t *testing.T) {
	tests := []struct {
		name  string
		pings []Ping
		asked string // Which host got each ping, and the one after them.
		fault []int  // Seconds that were the host's fault.
	}{
		{"all fine", []Ping{200, 200}, "111", nil},
		{"two lost", []Ping{Lost, Lost, 200}, "1111", nil},
		{"the host stopped", []Ping{Lost, Lost, Lost, 200, Lost, 200}, "1112122", []int{0, 1, 2, 4}},
		{"gone for 3 seconds", []Ping{Lost, Lost, Lost, 200, 200, 200}, "1112111", nil},
		{"gone for longer", []Ping{Lost, Lost, Lost, Lost, 200, 200}, "1112211", nil},
		{"no network in the middle", []Ping{Lost, Lost, Lost, Lost, NoNetwork, 200}, "1112221", nil},
		{"only the other is back", []Ping{Lost, Lost, Lost, Lost, 200, Lost, Lost, Lost, 200, Lost, 200}, "111221112122", []int{5, 6, 7, 9}},
		{"no network isn't the host's fault", []Ping{Lost, Lost, NoNetwork, Lost, Lost, 200}, "1111111", nil},
		{"no network while checking again", []Ping{Lost, Lost, Lost, 200, NoNetwork}, "111211", nil},
	}
	for _, tt := range tests {
		h := hosts{addrs: internetHosts}
		var fault []int
		asked := ""
		for i, p := range append(tt.pings, NotMeasured) {
			asked += map[bool]string{true: "1", false: "2"}[h.addr() == internetHosts[0]]
			for _, s := range h.heard(int64(i), p) {
				fault = append(fault, int(s))
			}
		}
		if asked != tt.asked || !slices.Equal(fault, tt.fault) {
			t.Errorf("%s: asked %s, host's fault %v, want %s and %v", tt.name, asked, fault, tt.asked, tt.fault)
		}
	}
}

// Most places have more than two. Every one gets its turn.
func TestHostsTakeTurns(t *testing.T) {
	addrs := []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2"), netip.MustParseAddr("192.0.2.3")}
	h := hosts{addrs: addrs}
	asked := map[netip.Addr]int{}
	for i := range 30 {
		asked[h.addr()]++
		h.heard(int64(i), Lost)
	}
	for _, a := range addrs {
		if asked[a] < 5 {
			t.Errorf("%v was asked %d times out of 30", a, asked[a])
		}
	}
	one := hosts{addrs: addrs[:1]}
	for i := range 10 {
		if one.heard(int64(i), Lost); one.addr() != addrs[0] {
			t.Fatal("left the only one there is")
		}
	}
	var none hosts
	if none.heard(0, NotMeasured); none.addr().IsValid() {
		t.Error("made up an address")
	}
}
