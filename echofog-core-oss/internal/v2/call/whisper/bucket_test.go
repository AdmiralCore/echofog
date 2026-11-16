package whisper

import (
	"testing"
	"time"
)

// §8 step 1: at most 120 datagrams a second per session peer, dropped before they are read.
func TestPerPeerDatagramBucket(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	for i := 0; i < 1000; i++ {
		u, _ := s.Frame(opus(30))
		g.rcv.Handle(from, u)
	}
	st := g.rcv.Stats()
	if st.DroppedRate < 800 {
		t.Fatalf("only %d of 1000 datagrams in one instant were dropped by the per-peer bucket", st.DroppedRate)
	}
	g.clk.Advance(2 * time.Second)
	u, _ := s.Frame(opus(30))
	before := g.nFrames()
	g.rcv.Handle(from, u)
	if g.nFrames() != before+1 {
		t.Fatal("the bucket did not refill")
	}
}

// §8: the seen entry lives 90 s, then is forgotten.
func TestSeenEntriesAreForgottenAfter90Seconds(t *testing.T) {
	g := newRig(t)
	s := g.sender(0xA1)
	g.rcv.Handle(dev(0xA1), s.Offer())
	g.rcv.Handle(dev(0xA1), s.End())
	if g.rcv.Stats().Seen != 1 {
		t.Fatalf("Seen = %d, want 1", g.rcv.Stats().Seen)
	}
	g.clk.Advance(91 * time.Second)
	g.rcv.Tick()
	if g.rcv.Stats().Seen != 0 {
		t.Fatalf("Seen = %d after 91 s, want 0", g.rcv.Stats().Seen)
	}
}
