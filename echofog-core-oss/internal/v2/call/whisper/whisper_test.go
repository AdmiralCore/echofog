package whisper

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"sync"
	"testing"
	"time"
)

type fclock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fclock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fclock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type rig struct {
	t      *testing.T
	clk    *fclock
	key    *ecdh.PrivateKey
	self   [32]byte
	callID string
	epoch  uint64
	admit  bool
	rcv    *Receiver

	mu     sync.Mutex
	starts []Event
	ends   []Event
	frames map[[8]byte][][]byte
}

func dev(b byte) [32]byte {
	var d [32]byte
	for i := range d {
		d[i] = b
	}
	return d
}

func newRig(t *testing.T) *rig {
	t.Helper()
	key, err := NewWhisperKey()
	if err != nil {
		t.Fatalf("NewWhisperKey: %v", err)
	}
	g := &rig{t: t, clk: &fclock{t: time.Unix(1_800_000_000, 0)}, key: key, self: dev(0xB0), callID: "call-1", epoch: 7, admit: true,
		frames: map[[8]byte][][]byte{}}
	g.rcv = NewReceiver(Config{
		Self:   g.self,
		CallID: func() string { return g.callID },
		Key:    func() *ecdh.PrivateKey { return g.key },
		Epoch:  func() uint64 { return g.epoch },
		Now:    g.clk.Now,
		Admit:  func([32]byte) bool { return g.admit },
		OnStart: func(e Event) {
			g.mu.Lock()
			g.starts = append(g.starts, e)
			g.mu.Unlock()
		},
		OnFrame: func(_ [32]byte, wid [8]byte, opus []byte) {
			g.mu.Lock()
			g.frames[wid] = append(g.frames[wid], append([]byte(nil), opus...))
			g.mu.Unlock()
		},
		OnEnd: func(e Event) {
			g.mu.Lock()
			g.ends = append(g.ends, e)
			g.mu.Unlock()
		},
	})
	return g
}

func (g *rig) sender(from byte) *Sender {
	g.t.Helper()
	s, err := NewSender(Params{CallID: g.callID, Whisperer: dev(from), Target: g.self, TargetWK: g.key.PublicKey().Bytes(), Epoch: g.epoch, Now: g.clk.Now()})
	if err != nil {
		g.t.Fatalf("NewSender: %v", err)
	}
	return s
}

func (g *rig) nStarts() int { g.mu.Lock(); defer g.mu.Unlock(); return len(g.starts) }
func (g *rig) nEnds() int   { g.mu.Lock(); defer g.mu.Unlock(); return len(g.ends) }
func (g *rig) nFrames() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, f := range g.frames {
		n += len(f)
	}
	return n
}

func opus(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + 1)
	}
	return b
}

// R12: every datagram is exactly 150 bytes, offers, units of any length, silence and the end marker alike.
func TestEveryDatagramIs150Bytes(t *testing.T) {
	g := newRig(t)
	s := g.sender(0xA1)
	if len(s.Offer()) != DatagramLen {
		t.Fatalf("offer is %d bytes", len(s.Offer()))
	}
	for _, n := range []int{0, 1, 60, 120} {
		u, err := s.Frame(opus(n))
		if err != nil || len(u) != DatagramLen {
			t.Fatalf("frame of %d bytes: len %d, err %v", n, len(u), err)
		}
	}
	if len(s.End()) != DatagramLen {
		t.Fatalf("end marker is %d bytes", len(s.End()))
	}
	if _, err := s.Frame(opus(121)); err == nil {
		t.Fatal("a 121-byte frame was sealed")
	}
}

func TestRoundTripAndEnd(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	if g.nStarts() != 1 {
		t.Fatalf("starts = %d, want 1", g.nStarts())
	}
	for i := 0; i < 5; i++ {
		u, _ := s.Frame(opus(40 + i))
		g.rcv.Handle(from, u)
	}
	if g.nFrames() != 5 {
		t.Fatalf("frames = %d, want 5", g.nFrames())
	}
	if got := g.frames[s.WID()][2]; !bytes.Equal(got, opus(42)) {
		t.Fatalf("frame 2 = %x", got)
	}
	g.rcv.Handle(from, s.End())
	if g.nEnds() != 1 || g.ends[0].Reason != EndMarkerSeen {
		t.Fatalf("ends = %+v", g.ends)
	}
	u, _ := s.Frame(opus(10))
	g.rcv.Handle(from, u)
	if g.nFrames() != 5 {
		t.Fatal("a unit after the end marker was played")
	}
}

// R1 / R7 / T-4: whoever is not the target cannot open the offer or the units, even holding every datagram.
func TestThirdCannotOpen(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	third := newRig(t) // another node: another whisper key, another device
	third.rcv.Handle(from, s.Offer())
	for i := 0; i < 10; i++ {
		u, _ := s.Frame(opus(50))
		third.rcv.Handle(from, u)
	}
	if third.nStarts() != 0 || third.nFrames() != 0 {
		t.Fatal("a member that is not the target opened the whisper")
	}
	// the target's key on another device identity (a redirected copy)
	started := false
	redirected := NewReceiver(Config{Self: dev(0xC3), CallID: func() string { return g.callID }, Key: func() *ecdh.PrivateKey { return g.key },
		Epoch: func() uint64 { return g.epoch }, Now: g.clk.Now, Admit: func([32]byte) bool { return true }, OnStart: func(Event) { started = true }})
	redirected.Handle(from, s.Offer())
	if started {
		t.Fatal("an offer redirected to another device identity opened")
	}
}

// R8: a new key for every press.
func TestPairKeyIsFreshPerPress(t *testing.T) {
	g := newRig(t)
	a, b := g.sender(0xA1), g.sender(0xA1)
	if a.WID() == b.WID() || bytes.Equal(a.Offer(), b.Offer()) {
		t.Fatal("two presses share a wid or an offer")
	}
	ua, _ := a.Frame(opus(30))
	ub, _ := b.Frame(opus(30))
	if len(ua) != DatagramLen || bytes.Equal(ua[13:], ub[13:]) {
		t.Fatal("two presses sealed the same frame to the same bytes")
	}
}

// R4: an offer is never accepted twice; an old or future one is not accepted at all.
func TestOfferReplayAndFreshness(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	g.rcv.Handle(from, s.End())
	g.clk.Advance(10 * time.Second)
	g.rcv.Handle(from, s.Offer())
	if g.nStarts() != 1 {
		t.Fatalf("a replayed offer started a second whisper (starts = %d)", g.nStarts())
	}
	old := g.sender(0xA2)
	g.clk.Advance(31 * time.Second)
	g.rcv.Handle(dev(0xA2), old.Offer())
	if g.nStarts() != 1 {
		t.Fatal("an offer 31 s old was accepted")
	}
	g2 := newRig(t)
	early := g2.sender(0xA3)
	g2.clk.Advance(45 * time.Second) // the sender's clock is 45 s behind the receiver's
	g2.rcv.Handle(dev(0xA3), early.Offer())
	if g2.nStarts() != 0 {
		t.Fatal("an offer whose t is 45 s off was accepted")
	}
}

// R5 / R28: a replayed unit is dropped; garbage with the right wid moves no window.
func TestUnitReplayAndGarbage(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	u1, _ := s.Frame(opus(30))
	g.rcv.Handle(from, u1)
	g.rcv.Handle(from, u1)
	if g.nFrames() != 1 {
		t.Fatalf("a replayed unit played twice (frames = %d)", g.nFrames())
	}
	wid := s.WID()
	for i := 0; i < 20; i++ { // garbage: right wid, huge seq, random body
		bad := make([]byte, DatagramLen)
		bad[0] = KindUnit
		copy(bad[1:9], wid[:])
		bad[9], bad[10], bad[11], bad[12] = 0x7f, 0xff, 0xff, byte(i)
		_, _ = rand.Read(bad[13:])
		g.rcv.Handle(from, bad)
	}
	u2, _ := s.Frame(opus(31))
	g.rcv.Handle(from, u2)
	if g.nFrames() != 2 {
		t.Fatalf("garbage moved the window: genuine unit not played (frames = %d)", g.nFrames())
	}
}

// R27: only the whisperer can end a whisper.
func TestEndOnlyFromTheKeyHolder(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	other := g.sender(0xA1) // another press of the same device: another key
	end := other.End()
	w := s.WID()
	copy(end[1:9], w[:])
	g.rcv.Handle(from, end)
	if g.nEnds() != 0 {
		t.Fatal("an end marker under another key ended the whisper")
	}
	g.rcv.Handle(dev(0xEE), s.End()) // the right marker, from another session
	if g.nEnds() != 0 {
		t.Fatal("an end marker from another session ended the whisper")
	}
}

// R2: silence for 2 s ends it; so does the 60 s limit, and nothing plays after.
func TestEndBySilenceAndByLimit(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	g.clk.Advance(2100 * time.Millisecond)
	g.rcv.Tick()
	if g.nEnds() != 1 || g.ends[0].Reason != EndSilence {
		t.Fatalf("ends = %+v, want one EndSilence", g.ends)
	}
	g = newRig(t)
	s = g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	for i := 0; i < 61*50; i++ {
		g.clk.Advance(20 * time.Millisecond)
		u, _ := s.Frame(opus(40))
		g.rcv.Handle(from, u)
		g.rcv.Tick()
	}
	if g.nEnds() != 1 || g.ends[0].Reason != EndLimit {
		t.Fatalf("ends = %+v, want one EndLimit", g.ends)
	}
	if n := g.nFrames(); n == 0 || n > 60*50+5 {
		t.Fatalf("%d frames played in a 60 s whisper", n)
	}
}

// R10: at most one start per 5 s per whisperer; 180 s of whisper time per 10 minutes.
func TestStartRateAndTimeBudget(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	a := g.sender(0xA1)
	g.rcv.Handle(from, a.Offer())
	g.rcv.Handle(from, a.End())
	b := g.sender(0xA1)
	g.clk.Advance(2 * time.Second)
	g.rcv.Handle(from, b.Offer())
	if g.nStarts() != 1 {
		t.Fatalf("a second start within 5 s was accepted (starts = %d)", g.nStarts())
	}
	g.clk.Advance(4 * time.Second)
	b = g.sender(0xA1)
	g.rcv.Handle(from, b.Offer())
	if g.nStarts() != 2 {
		t.Fatalf("a start after 5 s was refused (starts = %d)", g.nStarts())
	}
	// spend the 180 s budget with 60 s whispers
	g = newRig(t)
	for round := 0; round < 6; round++ {
		s := g.sender(0xA1)
		before := g.nStarts()
		g.rcv.Handle(from, s.Offer())
		for i := 0; i < 61*50 && g.nStarts() > before && g.nEnds() < g.nStarts(); i++ {
			g.clk.Advance(20 * time.Millisecond)
			u, _ := s.Frame(opus(40))
			g.rcv.Handle(from, u)
			g.rcv.Tick()
		}
		g.clk.Advance(6 * time.Second)
		g.rcv.Tick()
	}
	if g.nStarts() > 4 {
		t.Fatalf("%d whispers of 60 s started inside 10 minutes: the 180 s budget did not hold", g.nStarts())
	}
}

// R10: at most 60 units a second per whisper, and 2 whispers at once.
func TestUnitRateAndConcurrency(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	for i := 0; i < 400; i++ {
		u, _ := s.Frame(opus(40))
		g.rcv.Handle(from, u)
	}
	if n := g.nFrames(); n == 0 || n > 120 {
		t.Fatalf("%d frames in one instant from a sender 8x over the rate", n)
	}
	g = newRig(t)
	for _, b := range []byte{0xA1, 0xA2, 0xA3} {
		s := g.sender(b)
		g.rcv.Handle(dev(b), s.Offer())
	}
	if g.nStarts() != 2 {
		t.Fatalf("%d whispers play at once, want at most 2", g.nStarts())
	}
}

// R11 / R22: only 150-byte datagrams of a known kind; strict plaintext.
func TestShapeAndStrictPlaintext(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	for _, n := range []int{0, 1, 149, 151, 1200} {
		g.rcv.Handle(from, make([]byte, n))
	}
	bad := append([]byte{9}, make([]byte, 149)...)
	g.rcv.Handle(from, bad)
	if g.rcv.Stats().DroppedShape < 6 {
		t.Fatalf("DroppedShape = %d, want 6", g.rcv.Stats().DroppedShape)
	}
	g.rcv.Handle(from, s.Offer())
	long := make([]byte, 121)
	long[0] = 121 // len above 120 and not the end marker
	g.rcv.Handle(from, s.sealPlain(long))
	nz := make([]byte, 121)
	nz[0], nz[1], nz[100] = 3, 1, 1 // non-zero padding after len bytes
	g.rcv.Handle(from, s.sealPlain(nz))
	if g.nFrames() != 0 {
		t.Fatalf("a malformed plaintext was played (frames = %d)", g.nFrames())
	}
	ok := make([]byte, 121)
	ok[0], ok[1], ok[2], ok[3] = 3, 9, 8, 7
	g.rcv.Handle(from, s.sealPlain(ok))
	if g.nFrames() != 1 {
		t.Fatal("a well-formed plaintext was refused")
	}
}

// R17 / T-7: unauthenticated offers fill no place; the cost of unknown wids is bounded.
func TestUnauthenticatedOffersTakeNoPlaceAndAreRateBound(t *testing.T) {
	g := newRig(t)
	for i := 0; i < 1000; i++ {
		bad := make([]byte, DatagramLen)
		bad[0] = KindOffer
		_, _ = rand.Read(bad[1:])
		putTime(bad, g.clk.Now()) // fresh t so only the seal can refuse it
		g.rcv.Handle(dev(0xEE), bad)
	}
	st := g.rcv.Stats()
	if st.Seen != 0 || st.Active != 0 {
		t.Fatalf("forged offers took %d seen / %d active places", st.Seen, st.Active)
	}
	if st.DroppedRate < 990 {
		t.Fatalf("only %d of 1000 forged offers were stopped before crypto", st.DroppedRate)
	}
	s := g.sender(0xA1)
	g.rcv.Handle(dev(0xA1), s.Offer())
	if g.nStarts() != 1 {
		t.Fatal("an honest whisper was blocked by another peer's flood")
	}
}

// B4 / R35: five presses 5 s apart, the first copy of every offer lost, still start every time; repeats cost no token.
func TestOfferRepeatsAndTheBucket(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	for i := 0; i < 5; i++ {
		s := g.sender(0xA1)
		g.rcv.Handle(from, s.Offer()) // copy 2 (copy 1 was lost)
		g.rcv.Handle(from, s.Offer()) // copy 3
		if g.nStarts() != i+1 {
			t.Fatalf("press %d did not start (starts = %d)", i+1, g.nStarts())
		}
		g.rcv.Handle(from, s.End())
		g.clk.Advance(5 * time.Second)
	}
	if g.rcv.Stats().DroppedRate != 0 {
		t.Fatalf("repeats of an offer were counted against the rate (%d)", g.rcv.Stats().DroppedRate)
	}
}

func TestAdmitCallEpochAndPreviousCall(t *testing.T) {
	g := newRig(t)
	g.admit = false
	g.rcv.Handle(dev(0xA1), g.sender(0xA1).Offer())
	if g.nStarts() != 0 || g.rcv.Stats().DroppedAdmit == 0 {
		t.Fatal("a peer the room does not admit started a whisper")
	}
	g.admit = true
	// R15: an offer for another call
	o2, _ := NewSender(Params{CallID: "call-2", Whisperer: dev(0xA1), Target: g.self, TargetWK: g.key.PublicKey().Bytes(), Epoch: g.epoch, Now: g.clk.Now()})
	g.rcv.Handle(dev(0xA1), o2.Offer())
	if g.nStarts() != 0 {
		t.Fatal("an offer of another call started a whisper")
	}
	// the epoch: current or the one before, not a far one
	far, _ := NewSender(Params{CallID: g.callID, Whisperer: dev(0xA2), Target: g.self, TargetWK: g.key.PublicKey().Bytes(), Epoch: g.epoch + 5, Now: g.clk.Now()})
	g.rcv.Handle(dev(0xA2), far.Offer())
	if g.nStarts() != 0 {
		t.Fatal("an offer of a far epoch started a whisper")
	}
	prev, _ := NewSender(Params{CallID: g.callID, Whisperer: dev(0xA3), Target: g.self, TargetWK: g.key.PublicKey().Bytes(), Epoch: g.epoch - 1, Now: g.clk.Now()})
	g.rcv.Handle(dev(0xA3), prev.Offer())
	if g.nStarts() != 1 {
		t.Fatal("an offer of the previous epoch was refused")
	}
	// R40: the wk of the previous call of the same pair
	old := g.sender(0xA4)
	nk, _ := NewWhisperKey()
	g.key = nk
	g.rcv.Handle(dev(0xA4), old.Offer())
	if g.nStarts() != 1 {
		t.Fatal("an offer sealed to the previous call's wk opened")
	}
}

// R38 / R39: a unit reflected to the whisperer, or presented in another session, opens nothing.
func TestReflectionAndOtherSession(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	u, _ := s.Frame(opus(30))
	g.rcv.Handle(dev(0xA2), u) // the wid of session A1 shown in session A2
	if g.nFrames() != 0 {
		t.Fatal("a unit of another session's wid was played")
	}
	own, _ := NewWhisperKey()
	reflected := false
	refl := NewReceiver(Config{Self: from, CallID: func() string { return g.callID }, Key: func() *ecdh.PrivateKey { return own },
		Epoch: func() uint64 { return g.epoch }, Now: g.clk.Now, Admit: func([32]byte) bool { return true },
		OnStart: func(Event) { reflected = true }, OnFrame: func([32]byte, [8]byte, []byte) { reflected = true }})
	refl.Handle(g.self, s.Offer()) // the whisperer's own node receiving what it sent
	refl.Handle(g.self, u)
	if reflected {
		t.Fatal("a reflected offer or unit opened at the whisperer")
	}
}

func TestEndFromAndEndAll(t *testing.T) {
	g := newRig(t)
	from := dev(0xA1)
	s := g.sender(0xA1)
	g.rcv.Handle(from, s.Offer())
	g.rcv.EndFrom(from)
	if g.nEnds() != 1 || g.ends[0].Reason != EndForced {
		t.Fatalf("ends = %+v", g.ends)
	}
	u, _ := s.Frame(opus(30))
	g.rcv.Handle(from, u)
	if g.nFrames() != 0 {
		t.Fatal("a unit played after the whisper was ended")
	}
	g.clk.Advance(6 * time.Second)
	s2 := g.sender(0xA1)
	g.rcv.Handle(from, s2.Offer())
	g.rcv.EndAll()
	if g.rcv.Stats().Active != 0 || g.rcv.Stats().Seen != 0 {
		t.Fatalf("EndAll left state: %+v", g.rcv.Stats())
	}
}

// R16: wiped keys seal nothing.
func TestWipe(t *testing.T) {
	g := newRig(t)
	s := g.sender(0xA1)
	s.Wipe()
	if _, err := s.Frame(opus(10)); err == nil {
		t.Fatal("a wiped sender sealed a frame")
	}
}

func TestConcurrentHandle(t *testing.T) {
	g := newRig(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(b byte) {
			defer wg.Done()
			s := g.sender(b)
			for j := 0; j < 100; j++ {
				g.rcv.Handle(dev(b), s.Offer())
				u, _ := s.Frame(opus(30))
				g.rcv.Handle(dev(b), u)
				g.rcv.Tick()
			}
		}(0xA0 + byte(i))
	}
	wg.Wait()
}

// putTime writes t as the u64 of an offer (kind 1, wid 8, ep 8, then t).
func putTime(b []byte, t time.Time) {
	ms := uint64(t.UnixMilli())
	for i := 0; i < 8; i++ {
		b[17+i] = byte(ms >> (56 - 8*i))
	}
}
