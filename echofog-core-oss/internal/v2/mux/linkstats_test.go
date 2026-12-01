package mux

import (
	"net"
	"testing"
	"time"
)

// What a call's stream goes through must be countable at every queue, by the reason of a drop
// (STREAM-METRICS-1a).

// A datagram dropped because it waited too long is not one the queue had no room for.
func TestConnCountsStaleDatagramsApartFromAFullQueue(t *testing.T) {
	a, b := net.Pipe()
	gate := newGatedConn(a)
	sender := NewConn(gate, ConnConfig{Client: true, DatagramQueue: 50, DatagramMaxAge: 20 * time.Millisecond})
	receiver := NewConn(b, ConnConfig{})
	t.Cleanup(func() { sender.Close(); receiver.Close() })

	gate.shut()
	// the writer must already be stuck in a write: taking the queue after it was filled, it would
	// carry all of it off at once and nothing would be left to grow old
	if err := sender.SendDatagram([]byte("held")); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if now, _ := sender.DatagramQueue(); now == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the writer took nothing")
		}
	}
	for range 200 {
		if err := sender.SendDatagram([]byte("old")); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(60 * time.Millisecond)
	gate.release()
	deadline := time.Now().Add(5 * time.Second)
	for {
		l := sender.DatagramLoss()
		now, _ := sender.DatagramQueue()
		if now == 0 && l.Aged > 0 && l.QueueFull > 0 {
			// what the writer had already taken when the path stopped is not dropped
			if l.Aged+l.QueueFull > 200 || l.Aged > 50 || l.QueueFull < 100 || l.Total() != l.Aged+l.QueueFull {
				t.Fatalf("counted %+v of 200 into a queue of 50", l)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("counted %+v, %d still queued", l, now)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The queue tells its depth and the most it held since it was last asked.
func TestConnTellsItsDatagramQueue(t *testing.T) {
	a, b := net.Pipe()
	gate := newGatedConn(a)
	sender := NewConn(gate, ConnConfig{Client: true})
	receiver := NewConn(b, ConnConfig{})
	t.Cleanup(func() { sender.Close(); receiver.Close() })

	gate.shut()
	for range 40 {
		if err := sender.SendDatagram([]byte("d")); err != nil {
			t.Fatal(err)
		}
	}
	var q DatagramQueuer = sender
	now, peak := q.DatagramQueue()
	if peak < 20 || now > peak || peak > 40 {
		t.Fatalf("40 datagrams into a stopped path: now %d, peak %d", now, peak)
	}
	gate.release()
	deadline := time.Now().Add(5 * time.Second)
	for now != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		now, _ = q.DatagramQueue()
	}
	if now, peak = q.DatagramQueue(); now != 0 || peak != 0 {
		t.Fatalf("a drained queue asked again: now %d, peak %d", now, peak)
	}
}

type statsCarrier struct{ Carrier }

func (statsCarrier) CarrierStats() (CarrierStats, bool) {
	return CarrierStats{CwndBytes: 100, InflightBytes: 50, LostPackets: 3}, true
}

func TestCarrierStatsOf(t *testing.T) {
	if s, ok := CarrierStatsOf(statsCarrier{}); !ok || s.CwndBytes != 100 || s.LostPackets != 3 {
		t.Fatalf("%+v %v", s, ok)
	}
	if _, ok := CarrierStatsOf(struct{}{}); ok {
		t.Fatal("a carrier that counts nothing")
	}
}

// A session tells what it knows of the path it sends on: the call's statistics read it.
func TestSessionTellsOfItsActivePath(t *testing.T) {
	pr := sessionPair(t, false, nil)
	if _, err := pr.a.Ping(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	info, ok := pr.a.LinkInfo()
	if !ok || info.Kind != PathDirect || info.PathID != 0 {
		t.Fatalf("path %+v %v", info, ok)
	}
	if info.RTT <= 0 || info.MinRTT <= 0 || info.MinRTT > info.RTT {
		t.Fatalf("round trip %v, lowest %v", info.RTT, info.MinRTT)
	}
	pr.a.Close()
	if _, ok := pr.a.LinkInfo(); ok {
		t.Fatal("a closed session has no path")
	}
}

// Which path is active is asked every tick: it must not take the queue's peak.
func TestSessionNamesItsActivePath(t *testing.T) {
	pr := sessionPair(t, false, nil)
	if id, kind, ok := pr.a.ActivePath(); !ok || id != 0 || kind != PathDirect {
		t.Fatalf("active path %d %v %v", id, kind, ok)
	}
	pr.a.Close()
	if _, _, ok := pr.a.ActivePath(); ok {
		t.Fatal("a closed session has no path")
	}
}

// What carries a path is part of what it tells (STREAM-METRICS-1a).
func TestSessionTellsItsPathsCarrier(t *testing.T) {
	pr := sessionPair(t, false, nil)
	if got := CarrierNameOf(struct{}{}); got != "" {
		t.Fatalf("a carrier that tells nothing is named %q", got)
	}
	pr.path0.ca.SetCarrierName("reality2-tcp")
	if got := CarrierNameOf(pr.path0.ca); got != "reality2-tcp" {
		t.Fatalf("the connection is named %q", got)
	}
	if info, ok := pr.a.LinkInfo(); !ok || info.CarrierName != "reality2-tcp" {
		t.Fatalf("the path's carrier %q %v", info.CarrierName, ok)
	}
}
