package whisper

import (
	"testing"
	"time"
)

// dev2 makes many distinct devices.
func dev2(i int) [32]byte {
	var d [32]byte
	d[0], d[1], d[2] = byte(i), byte(i>>8), 0x7e
	return d
}

// §8 step 7: at most 256 seen entries per call: the 257th offer inside the 90 s is dropped, and counters do not grow.
func TestSeenSetIsBoundedAt256(t *testing.T) {
	g := newRig(t)
	for i := 0; i < 300; i++ {
		d := dev2(i)
		s, err := NewSender(Params{CallID: g.callID, Whisperer: d, Target: g.self, TargetWK: g.key.PublicKey().Bytes(), Epoch: g.epoch, Now: g.clk.Now()})
		if err != nil {
			t.Fatal(err)
		}
		g.rcv.Handle(d, s.Offer())
		g.rcv.Handle(d, s.End())
		g.clk.Advance(100 * time.Millisecond) // 30 s in all: well inside the 90 s a seen entry lives
	}
	st := g.rcv.Stats()
	if st.Seen != 256 || g.nStarts() != 256 {
		t.Fatalf("seen = %d, starts = %d; want 256 and 256", st.Seen, g.nStarts())
	}
	if st.DroppedLimit == 0 {
		t.Fatal("the offers past the bound were not counted as dropped by a limit")
	}
}

// §8 step 8: at most 60 units a second per whisper: exactly the burst of one second in one instant, and a second later
// the bucket has filled again.
func TestUnitBucketIsSixtyAndRefills(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	for i := 0; i < 200; i++ {
		u, _ := s.Frame(opus(30))
		g.rcv.Handle(from, u)
	}
	if n := g.nFrames(); n != 60 {
		t.Fatalf("%d frames in one instant, want exactly 60", n)
	}
	g.clk.Advance(time.Second)
	for i := 0; i < 200; i++ {
		u, _ := s.Frame(opus(30))
		g.rcv.Handle(from, u)
	}
	if n := g.nFrames(); n != 120 {
		t.Fatalf("%d frames after a second, want 120", n)
	}
}

// §8 step 1: 120 datagrams a second per session peer, counted before anything is read: shape-valid datagrams for a
// whisper that does not exist are all dropped as unknown, but only the first 120 get past the bucket.
func TestPeerBucketIsOneHundredTwentyAndRefills(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	bad := make([]byte, DatagramLen)
	bad[0] = KindUnit
	for i := 0; i < 300; i++ {
		g.rcv.Handle(from, bad)
	}
	st := g.rcv.Stats()
	if st.DroppedKnown != 120 || st.DroppedRate != 180 {
		t.Fatalf("known = %d, rate = %d; want 120 and 180", st.DroppedKnown, st.DroppedRate)
	}
	g.clk.Advance(time.Second)
	for i := 0; i < 130; i++ {
		g.rcv.Handle(from, bad)
	}
	if st := g.rcv.Stats(); st.DroppedKnown != 240 {
		t.Fatalf("known = %d after a second, want 240", st.DroppedKnown)
	}
}

// §5: the end marker is a unit of 0xFF followed by zeros; a tail that is not zero does not end the whisper.
func TestEndMarkerWithATailIsNotAnEnd(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	tail := make([]byte, 121)
	tail[0], tail[40] = EndMarker, 1
	g.rcv.Handle(from, s.sealPlain(tail))
	if g.nEnds() != 0 {
		t.Fatal("an end marker with a tail ended the whisper")
	}
	g.rcv.Handle(from, s.End())
	if g.nEnds() != 1 {
		t.Fatal("the genuine end marker did not end it")
	}
}

// the list of who whispers now, for the revalidation of a going whisper
func TestActivePeersListsWhoWhispersNow(t *testing.T) {
	g := newRig(t)
	a, b := g.sender(0xA1), g.sender(0xA2)
	g.rcv.Handle(dev(0xA1), a.Offer())
	g.rcv.Handle(dev(0xA2), b.Offer())
	if got := g.rcv.ActivePeers(); len(got) != 2 {
		t.Fatalf("active peers = %d, want 2", len(got))
	}
	g.rcv.EndFrom(dev(0xA1))
	if got := g.rcv.ActivePeers(); len(got) != 1 || got[0] != dev(0xA2) {
		t.Fatalf("active peers after one ended = %v", got)
	}
}
