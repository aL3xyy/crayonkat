package tunnel

import (
	"testing"
	"time"
)

func TestParseStats(t *testing.T) {
	s := parseStats("private_key=ab\nlisten_port=51820\nlast_handshake_time_sec=1700000000\nlast_handshake_time_nsec=5\ntx_bytes=300\nrx_bytes=200\nerrno=0\n")
	if s.rx != 200 || s.tx != 300 || !s.shook.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("%+v", s)
	}
	if s := parseStats("last_handshake_time_sec=0\n"); !s.shook.IsZero() {
		t.Error("connected, though nobody ever answered")
	}
}

func TestHeard(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	e := &engine{heardAt: t0}
	at := func(sec int, rx, tx uint64) bool {
		now := t0.Add(time.Duration(sec) * time.Second)
		return e.isQuiet(now, stats{rx: rx, tx: tx, shook: t0})
	}
	if at(2, 100, 100) {
		t.Error("quiet right after an answer")
	}
	if at(60, 100, 164) {
		t.Error("quiet, though only the bit that keeps the way open went out")
	}
	if at(10, 200, 9000) || at(20, 200, 20000) {
		t.Error("quiet too early")
	}
	if !at(30, 200, 30000) {
		t.Error("not quiet, though nothing came back for 20 seconds")
	}
	if at(32, 300, 31000) {
		t.Error("still quiet after an answer")
	}
	if !at(300, 400, 31000) {
		t.Error("not quiet, though the last handshake is too old")
	}
}
