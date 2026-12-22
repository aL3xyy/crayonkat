//go:build windows

package engine

import (
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/netmerge/nics"
)

var (
	upServer    = netip.MustParseAddr("203.0.113.5")
	otherServer = netip.MustParseAddr("203.0.113.6")
)

func homeAndPhone() *Scheduler {
	s := NewScheduler([]nics.Nic{
		{Name: "home", Index: 9001, IP: net.IPv4(127, 0, 0, 2), Weight: 1},
		{Name: "phone", Index: 9002, IP: net.IPv4(127, 0, 0, 3), Weight: 1, Phone: true},
	})
	s.SetAuto(true)
	return s
}

// open opens n connections at once and counts them by link.
func open(s *Scheduler, peer netip.Addr, n int) map[string]int {
	got := map[string]int{}
	for range n {
		sl := s.acquire(Fam4, nil, 0, peer)
		s.track(sl, Fam4)
		got[sl.Name]++
	}
	return got
}

func TestUploadsKeepOffAPhone(t *testing.T) {
	s := homeAndPhone()
	first := s.acquire(Fam4, nil, 0, upServer)
	a := s.track(first, Fam4)
	a.peer = upServer
	a.bytes.Add(10 << 20)
	a.out.Add(10 << 20)
	s.Tick(time.Second)
	if got := open(s, upServer, 6); got["phone"] != 0 {
		t.Errorf("an upload got %v", got)
	}
}

func TestDownloadsStillUseBoth(t *testing.T) {
	s := homeAndPhone()
	a := s.track(s.acquire(Fam4, map[string]struct{}{"phone": {}}, 0, upServer), Fam4)
	a.peer = upServer
	a.bytes.Add(10 << 20)
	a.out.Add(10 << 20)
	s.Tick(time.Second)
	if got := open(homeAndPhone(), otherServer, 8); got["phone"] != 2 {
		t.Errorf("a download alone got %v, want 2 on the phone", got)
	}
	if got := open(s, otherServer, 8); got["phone"] != 2 {
		t.Errorf("a download next to an upload got %v", got)
	}
	// The same server sends now, like in the next round of a speed test.
	a.bytes.Add(10 << 20)
	s.Tick(time.Second)
	if got := open(s, upServer, 8); got["phone"] == 0 {
		t.Errorf("a download from a server that got an upload before: %v", got)
	}
}

func TestUploadIsForgotten(t *testing.T) {
	s := homeAndPhone()
	now := time.Now()
	s.now = func() time.Time { return now }
	s.mu.Lock()
	s.noteDirection(upServer, 0, 1<<20, time.Second, now)
	s.mu.Unlock()
	now = now.Add(uploadFor + time.Second)
	s.Tick(time.Second)
	if len(s.uploadTo) != 0 {
		t.Error("still remembered")
	}
}

// A phone with 5G can upload faster than the line at home.
func TestMeasuredUploadsDecide(t *testing.T) {
	s := homeAndPhone()
	s.SetSpeeds(map[string]Speed{"home": {100, 5}, "phone": {100, 60}})
	s.uploadTo = map[netip.Addr]time.Time{upServer: s.now().Add(time.Minute)}
	if got := open(s, upServer, 6); got["home"] != 0 {
		t.Errorf("got %v, want all on the phone", got)
	}
	s = homeAndPhone()
	s.SetSpeeds(map[string]Speed{"home": {100, 50}, "phone": {100, 40}})
	s.uploadTo = map[netip.Addr]time.Time{upServer: s.now().Add(time.Minute)}
	if got := open(s, upServer, 6); got["home"] != 3 {
		t.Errorf("got %v, want both, they're about the same", got)
	}
}

// If the good link is gone, the slow one is better than none.
func TestUploadFallsBack(t *testing.T) {
	s := homeAndPhone()
	s.uploadTo = map[netip.Addr]time.Time{upServer: s.now().Add(time.Minute)}
	if sl := s.acquire(Fam4, map[string]struct{}{"home": {}}, 0, upServer); sl == nil || sl.Name != "phone" {
		t.Errorf("got %v", sl)
	}
}

// Once uploads were measured, a connection that's alone goes where an upload
// would be fine too, as long as both download the same.
func TestALoneConnectionAvoidsTheSlowUpload(t *testing.T) {
	for range 20 {
		s := homeAndPhone()
		s.SetSpeeds(map[string]Speed{"home": {300, 250}, "phone": {46, 8}})
		if sl := s.acquire(Fam4, nil, 0, otherServer); sl.Name != "home" {
			t.Fatal("it went to the phone")
		}
	}
}

// Before the first speed test nobody knows how slow the phone is. Most are much
// slower than the line at home, and then a page or a download that lands there
// crawls.
func TestAPhoneOnlyHelpsOutUntilItsMeasured(t *testing.T) {
	for range 20 {
		if got := open(homeAndPhone(), otherServer, 3); got["phone"] != 0 {
			t.Fatalf("not measured: %v, want the first three at home", got)
		}
	}
	s := homeAndPhone()
	s.SetSpeeds(map[string]Speed{"home": {300, 250}}) // The phone came later.
	if got := open(s, otherServer, 3); got["phone"] != 0 {
		t.Errorf("only home measured: %v", got)
	}
	s.SetSpeeds(map[string]Speed{"home": {50, 10}, "phone": {300, 60}})
	if got := open(s, upServer, 4); got["phone"] == 0 {
		t.Errorf("measured and fast: %v, want some on the phone", got)
	}
	phones := NewScheduler([]nics.Nic{
		{Name: "a", Index: 9001, IP: net.IPv4(127, 0, 0, 2), Weight: 1, Phone: true},
		{Name: "b", Index: 9002, IP: net.IPv4(127, 0, 0, 3), Weight: 1, Phone: true},
	})
	phones.SetAuto(true)
	if got := open(phones, otherServer, 4); got["a"] != 2 {
		t.Errorf("two phones: %v, want half and half", got)
	}
}

// Not every phone looks like one, and a second router can be slow too. So the
// line Windows would use without us stays the main one until all are measured.
func TestTheUsualLineComesFirstUntilMeasured(t *testing.T) {
	for _, c := range []struct {
		name        string
		usual, more nics.Nic
	}{
		{"hotspot of an Android phone", nics.Nic{Metric: 25}, nics.Nic{Metric: 45, Kind: nics.WiFi}},
		{"Android by USB, though Windows likes it better", nics.Nic{Metric: 45, Kind: nics.WiFi}, nics.Nic{Metric: 25, Kind: nics.Phone}},
	} {
		c.usual.Name, c.usual.Index, c.usual.IP, c.usual.Weight = "usual", 9001, net.IPv4(127, 0, 0, 2), 1
		c.more.Name, c.more.Index, c.more.IP, c.more.Weight = "more", 9002, net.IPv4(127, 0, 0, 3), 1
		s := NewScheduler([]nics.Nic{c.more, c.usual})
		s.SetAuto(true)
		if got := open(s, otherServer, 8); got["more"] != 2 {
			t.Errorf("%s: %v, want 2 of 8 on the other one", c.name, got)
		}
		s.SetSpeeds(map[string]Speed{"usual": {100, 40}, "more": {90, 40}})
		if got := open(s, upServer, 8); got["more"] < 3 {
			t.Errorf("%s, measured and about as fast: %v", c.name, got)
		}
	}
}

// Browsers load whole pages and videos over one QUIC connection. Nobody knows
// which server a UDP socket will talk to, so it can't be every fourth.
func TestUDPKeepsOffASpareLink(t *testing.T) {
	slow := map[string]Speed{"home": {300, 250}, "phone": {46, 8}}
	for name, speeds := range map[string]map[string]Speed{"not measured": nil, "measured": slow} {
		s := homeAndPhone()
		s.SetSpeeds(speeds)
		open(s, otherServer, 3) // Home is busy, so the phone looks free.
		for range 20 {
			if sl := s.AcquireUDP(Fam4, nil, 0); sl.Name != "home" {
				t.Fatalf("%s: it went to the phone", name)
			}
		}
		if sl := s.AcquireUDP(Fam4, map[string]struct{}{"home": {}}, 0); sl == nil || sl.Name != "phone" {
			t.Errorf("%s, without home: %v", name, sl)
		}
	}
	s := homeAndPhone()
	s.SetSpeeds(map[string]Speed{"home": {100, 40}, "phone": {90, 40}})
	open(s, otherServer, 1)
	phone := 0
	for range 40 {
		if s.AcquireUDP(Fam4, nil, 0).Name == "phone" {
			phone++
		}
	}
	if phone == 0 {
		t.Error("two fast ones: UDP never used the phone")
	}
}

// Browsers use the connections of a download again for an upload, so a phone
// that only helps out gets few of each server's.
func TestASpareLinkGetsEveryFourth(t *testing.T) {
	s := homeAndPhone()
	s.SetSpeeds(map[string]Speed{"home": {315, 353}, "phone": {46, 8}})
	for _, peer := range []netip.Addr{upServer, otherServer} {
		if got := open(s, peer, 3); got["phone"] != 0 {
			t.Errorf("the first three: %v", got)
		}
		if got := open(s, peer, 5); got["phone"] != 2 {
			t.Errorf("the next five: %v, want 2 on the phone", got)
		}
	}
	// Closed ones don't count anymore.
	home := s.slots[0]
	for range 6 {
		s.leavePeer(upServer, home)
	}
	if got := open(s, upServer, 5); got["phone"] != 0 {
		t.Errorf("with two on the phone already: %v", got)
	}
	for _, sl := range s.slots {
		for range 20 {
			s.leavePeer(upServer, sl)
			s.leavePeer(otherServer, sl)
		}
	}
	if len(s.peers) != 0 {
		t.Errorf("servers without connections are remembered: %v", s.peers)
	}
}

// A phone that downloads well gets its full share, even if it uploads badly.
func TestAFastDownloadIsNoSpare(t *testing.T) {
	s := homeAndPhone()
	s.SetSpeeds(map[string]Speed{"home": {50, 50}, "phone": {80, 5}})
	if got := open(s, otherServer, 8); got["phone"] != 4 {
		t.Errorf("got %v, want half and half", got)
	}
}

// The speeds come while connections are open, and a cable gets unplugged.
func TestSpareCountFollowsChanges(t *testing.T) {
	s := homeAndPhone()
	home, phone := s.slots[0], s.slots[1]
	s.mu.Lock()
	for _, sl := range []*Slot{home, home, home, phone} {
		s.joinPeer(upServer, sl)
	}
	s.mu.Unlock()
	s.SetSpeeds(map[string]Speed{"home": {315, 353}, "phone": {46, 8}})
	if got := open(s, upServer, 3); got["phone"] != 0 {
		t.Errorf("the phone has one of seven: %v", got)
	}
	home.present = false
	s.leavePeer(upServer, phone)
	home.present = true
	if got := open(s, upServer, 1); got["phone"] != 1 {
		t.Errorf("the phone has none anymore: %v", got)
	}
}

// Many lines at home upload slowly, so the phone's upload says nothing about
// its download.
func TestASlowDownloadIsSpareWhateverItUploads(t *testing.T) {
	for _, phone := range []Speed{{40, 10}, {40, 60}} {
		s := homeAndPhone()
		s.SetSpeeds(map[string]Speed{"home": {300, 20}, "phone": phone})
		if got := open(s, otherServer, 8); got["phone"] != 2 {
			t.Errorf("%v: %v, want 2 of 8 on the phone", phone, got)
		}
		for range 20 {
			if s.AcquireUDP(Fam4, nil, 0).Name != "home" {
				t.Fatalf("%v: UDP went to the phone", phone)
			}
		}
	}
	// An upload goes where uploads are fast.
	s := homeAndPhone()
	s.SetSpeeds(map[string]Speed{"home": {300, 5}, "phone": {40, 60}})
	s.uploadTo = map[netip.Addr]time.Time{upServer: s.now().Add(time.Minute)}
	if got := open(s, upServer, 6); got["home"] != 0 {
		t.Errorf("upload: %v, want all on the phone", got)
	}
}

// With the best line out, the next best takes over, not all of the rest alike.
func TestSpareOnlyLooksAtLinksThatWork(t *testing.T) {
	for name, speeds := range map[string]map[string]Speed{
		"not measured": nil,
		"measured":     {"cable": {300, 250}, "wifi": {100, 50}, "phone": {10, 2}},
	} {
		s := NewScheduler([]nics.Nic{
			{Name: "cable", Index: 9001, IP: net.IPv4(127, 0, 0, 2), Weight: 1, Metric: 25},
			{Name: "wifi", Index: 9002, IP: net.IPv4(127, 0, 0, 3), Weight: 1, Metric: 45},
			{Name: "phone", Index: 9003, IP: net.IPv4(127, 0, 0, 4), Weight: 1, Metric: 50, Kind: nics.Phone},
		})
		s.SetAuto(true)
		s.SetSpeeds(speeds)
		s.SetState(s.slots[0], Fam4, false)
		if got := open(s, otherServer, 8); got["phone"] != 2 || got["wifi"] != 6 {
			t.Errorf("%s: %v, want 6 on wifi and 2 on the phone", name, got)
		}
		for range 20 {
			if sl := s.AcquireUDP(Fam4, nil, 0); sl.Name != "wifi" {
				t.Fatalf("%s: UDP went to %s", name, sl.Name)
			}
		}
	}
}

// Windows often gives a cable and a hotspot the same metric.
func TestACableComesFirstWhenWindowsLikesBothTheSame(t *testing.T) {
	s := NewScheduler([]nics.Nic{
		{Name: "hotspot", Index: 9002, IP: net.IPv4(127, 0, 0, 3), Weight: 1, Metric: 35, Kind: nics.WiFi},
		{Name: "cable", Index: 9001, IP: net.IPv4(127, 0, 0, 2), Weight: 1, Metric: 35, Kind: nics.Ethernet},
	})
	s.SetAuto(true)
	if got := open(s, otherServer, 8); got["hotspot"] != 2 {
		t.Errorf("got %v, want 2 of 8 on the hotspot", got)
	}
}

// A call keeps its link to itself if another good one is free. A slow one isn't
// worth it: everything else would crawl for as long as the call lasts.
func TestACallDoesntPushEverythingToASpareLink(t *testing.T) {
	s := homeAndPhone()
	s.SetGameMode(true)
	s.slots[0].gameActive = true
	if got := open(s, otherServer, 8); got["phone"] != 2 {
		t.Errorf("slow phone: %v, want 2 of 8 on it", got)
	}
	if sl := s.AcquireUDP(Fam4, nil, 0); sl.Name != "home" {
		t.Error("slow phone: UDP went there")
	}
	s = homeAndPhone()
	s.SetGameMode(true)
	s.SetSpeeds(map[string]Speed{"home": {100, 40}, "phone": {90, 40}})
	s.slots[0].gameActive = true
	if got := open(s, otherServer, 8); got["home"] != 0 {
		t.Errorf("fast phone: %v, want all on it", got)
	}
}
