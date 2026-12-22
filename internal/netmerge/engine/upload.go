//go:build windows

package engine

import (
	"net/netip"
	"time"
)

// This file is CrayonKat's, not net-merge's.
//
// Mobile internet often downloads well and uploads badly. The weights only know
// how much a link moves in total, so a phone got every third connection of an
// upload too, and each of those crawled. Which way a connection will go isn't
// known when it opens, and it can't change links later. But an upload is mostly
// more than one connection to the same server, so the ones after the first
// second can do better.

const (
	// uploadFor is how long a server counts as one that's uploaded to, after
	// the last second that looked like it.
	uploadFor = 30 * time.Second
	// oneWay is how many bytes a second make a connection an upload or a
	// download, if there are four times as many as the other way.
	oneWay = 64 << 10
	// slowUpload is the part of the best link's upload that's too little to
	// send an upload there.
	slowUpload = 0.25
	// spareDown is the part of the best link's download up to which a link with
	// a slow upload only gets every spareEvery-th connection to a server. That
	// little is used up by a connection or two. More of them there wouldn't make
	// a download faster, but browsers use them again for the next upload.
	spareDown  = 0.35
	spareEvery = 4
)

// peerFlows counts the open connections to one server, by link.
type peerFlows map[*Slot]int

// joinPeer and leavePeer count a connection to peer. The caller of joinPeer
// holds s.mu, the one of leavePeer doesn't.
func (s *Scheduler) joinPeer(peer netip.Addr, sl *Slot) {
	if !peer.IsValid() {
		return
	}
	if s.peers == nil {
		s.peers = map[netip.Addr]peerFlows{}
	}
	if s.peers[peer] == nil {
		s.peers[peer] = peerFlows{}
	}
	s.peers[peer][sl]++
}

func (s *Scheduler) leavePeer(peer netip.Addr, sl *Slot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.peers[peer]
	if p == nil {
		return
	}
	if p[sl]--; p[sl] <= 0 {
		delete(p, sl)
	}
	if len(p) == 0 {
		delete(s.peers, peer)
	}
}

// spare is whether sl was measured to be so much slower than another link, both
// ways, that it only helps out. The caller holds s.mu.
func (s *Scheduler) spare(sl *Slot) bool {
	me := s.speeds[sl.key]
	if me.Down <= 0 || me.Up <= 0 {
		return false
	}
	for _, other := range s.slots {
		if v := s.speeds[other.key]; other.present && me.Down <= spareDown*v.Down && me.Up < slowUpload*v.Up {
			return true
		}
	}
	return false
}

// forPeer leaves out the links of pool that shouldn't get the next connection to
// peer. It never leaves out all of them. The caller holds s.mu.
func (s *Scheduler) forPeer(pool []*Slot, slow map[*Slot]bool, peer netip.Addr, now time.Time) []*Slot {
	if !peer.IsValid() {
		return pool
	}
	all, spare := 0, 0
	for sl, n := range s.peers[peer] {
		all += n
		if s.spare(sl) { // Asked every time, because links come, go and get measured.
			spare += n
		}
	}
	upload, full := now.Before(s.uploadTo[peer]), (spare+1)*spareEvery > all+1
	var left []*Slot
	for _, sl := range pool {
		if upload && slow[sl] || full && s.spare(sl) {
			continue
		}
		left = append(left, sl)
	}
	if len(left) == 0 {
		return pool
	}
	return left
}

// Speed is what an adapter was measured to do, in Mbit/s.
type Speed struct {
	Down float64 `json:"down"`
	Up   float64 `json:"up"`
}

// SetSpeeds tells how fast each adapter is, by name. One that isn't in there
// wasn't measured.
func (s *Scheduler) SetSpeeds(speeds map[string]Speed) {
	s.mu.Lock()
	s.speeds = speeds
	s.mu.Unlock()
}

// noteDirection looks at what one connection moved in the last second. The
// caller holds s.mu.
func (s *Scheduler) noteDirection(peer netip.Addr, in, out int64, dt time.Duration, now time.Time) {
	if !peer.IsValid() {
		return
	}
	least := int64(oneWay * dt.Seconds())
	switch {
	case out >= least && out > 4*in:
		if s.uploadTo == nil {
			s.uploadTo = map[netip.Addr]time.Time{}
		}
		s.uploadTo[peer] = now.Add(uploadFor)
	case in >= least && in > 4*out:
		delete(s.uploadTo, peer) // A download again, which every link is good for.
	}
}

// forgetUploads drops the servers nothing is uploaded to anymore. The caller
// holds s.mu.
func (s *Scheduler) forgetUploads(now time.Time) {
	for peer, until := range s.uploadTo {
		if now.After(until) {
			delete(s.uploadTo, peer)
		}
	}
}

// slowUploads are the links in pool that upload much slower than another one
// there. Without a measurement of all of them, that's phones, next to anything
// else. The caller holds s.mu.
func (s *Scheduler) slowUploads(pool []*Slot) map[*Slot]bool {
	best, measured, phones := 0.0, true, 0
	for _, sl := range pool {
		v := s.speeds[sl.key].Up
		best, measured = max(best, v), measured && v > 0
		if sl.phone.Load() {
			phones++
		}
	}
	slow := map[*Slot]bool{}
	for _, sl := range pool {
		if measured && s.speeds[sl.key].Up < slowUpload*best || !measured && sl.phone.Load() && phones < len(pool) {
			slow[sl] = true
		}
	}
	return slow
}
