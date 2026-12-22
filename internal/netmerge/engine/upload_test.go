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
	if got := open(homeAndPhone(), otherServer, 8); got["phone"] != 4 {
		t.Errorf("a download alone got %v, want half and half", got)
	}
	if got := open(s, otherServer, 8); got["phone"] < 4 {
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
