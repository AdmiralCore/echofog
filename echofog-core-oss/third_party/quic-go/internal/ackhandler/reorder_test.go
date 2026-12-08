package ackhandler

import (
	"testing"
	"time"

	"github.com/apernet/quic-go/internal/monotime"
	"github.com/apernet/quic-go/internal/protocol"
	"github.com/apernet/quic-go/internal/utils"
	"github.com/apernet/quic-go/internal/wire"
)

// Tests of the adaptive reordering tolerance (STREAM-FIX-3): a spurious loss raises the packet and time
// thresholds of the loss detector, within bounds, and the raise decays when no spurious loss follows.

type nopFrames struct{ lost int }

func (*nopFrames) OnAcked(wire.Frame)  {}
func (n *nopFrames) OnLost(wire.Frame) { n.lost++ }

type reorderRig struct {
	t  *testing.T
	h  *sentPacketHandler
	fh *nopFrames
	t0 monotime.Time
}

func newReorderRig(t *testing.T) *reorderRig {
	rtt := utils.NewRTTStats()
	rtt.UpdateRTT(30*time.Millisecond, 0)
	h := NewSentPacketHandler(0, 1200, rtt, &utils.ConnectionStats{}, true, false,
		func(protocol.PacketNumber) {}, protocol.PerspectiveClient, false, nil, utils.DefaultLogger).(*sentPacketHandler)
	h.SetCongestionControl(&stubCC{})
	return &reorderRig{t: t, h: h, fh: &nopFrames{}, t0: monotime.Now()}
}

func (r *reorderRig) at(d time.Duration) monotime.Time { return r.t0.Add(d) }

// send sends packet pn at offset d.
func (r *reorderRig) send(pn protocol.PacketNumber, d time.Duration) {
	r.h.SentPacket(r.at(d), pn, -1, nil, []Frame{{Frame: &wire.PingFrame{}, Handler: r.fh}},
		protocol.Encryption1RTT, protocol.ECNNon, 1200, false, false)
}

func (r *reorderRig) ack(d time.Duration, ranges ...wire.AckRange) {
	r.t.Helper()
	if _, err := r.h.ReceivedAck(&wire.AckFrame{AckRanges: ranges}, protocol.Encryption1RTT, r.at(d)); err != nil {
		r.t.Fatal(err)
	}
}

// overtake sends packets 0..n-1 one millisecond apart, acks all but the first `late`, which makes the
// detector declare them lost, and then acks them too (late): a spurious loss of reordering `n-late`.
func (r *reorderRig) overtake(n, late protocol.PacketNumber, lateBy time.Duration) {
	for pn := protocol.PacketNumber(0); pn < n; pn++ {
		r.send(pn, time.Duration(pn)*time.Millisecond)
	}
	base := time.Duration(n) * time.Millisecond
	r.ack(base+30*time.Millisecond, wire.AckRange{Smallest: late, Largest: n - 1})
	if got := r.fh.lost; got != int(late) {
		r.t.Fatalf("setup: %d packets declared lost, want %d", got, late)
	}
	// a newer packet rides along, as in a real flow: an ACK that acknowledges nothing new is ignored
	r.send(n, base+lateBy) // its own round trip is a normal 30 ms
	r.ack(base+lateBy+30*time.Millisecond, wire.AckRange{Smallest: 0, Largest: n})
}

func TestSpuriousLossRaisesTheReorderingTolerance(t *testing.T) {
	r := newReorderRig(t)
	if r.h.pktThreshold != 0 || r.h.lossDelayMin != 0 {
		t.Fatal("a fresh handler already has a raised tolerance")
	}
	r.overtake(20, 10, 50*time.Millisecond)
	// packets 0..9 were declared lost and then acked: the farthest was overtaken by 19 packets
	if r.h.pktThreshold < 20 {
		t.Fatalf("packet threshold = %d, want at least maxPacketReordering+1 = 20", r.h.pktThreshold)
	}
	if r.h.lossDelayMin < 50*time.Millisecond {
		t.Fatalf("loss delay = %v, want above the 50 ms the late packets took", r.h.lossDelayMin)
	}
}

// The raise is bounded, whatever the peer makes it look like.
func TestReorderingToleranceIsBounded(t *testing.T) {
	r := newReorderRig(t)
	r.overtake(400, 200, 5*time.Second)
	if r.h.pktThreshold != maxPacketThreshold {
		t.Fatalf("packet threshold = %d, want the cap %d", r.h.pktThreshold, maxPacketThreshold)
	}
	if r.h.lossDelayMin != maxLossDelay {
		t.Fatalf("loss delay = %v, want the cap %v", r.h.lossDelayMin, maxLossDelay)
	}
}

// Without spurious losses the raise decays back to the default: first halving after the decay step,
// nothing left after a long quiet.
func TestReorderingToleranceDecays(t *testing.T) {
	r := newReorderRig(t)
	r.overtake(400, 200, 5*time.Second)
	at := r.h.toleranceAt
	r.h.decayTolerance(at.Add(minToleranceDecay - time.Millisecond))
	if r.h.pktThreshold != maxPacketThreshold || r.h.lossDelayMin != maxLossDelay {
		t.Fatal("the tolerance decayed before the first step")
	}
	r.h.decayTolerance(at.Add(max(toleranceDecayRTTs*r.h.rttStats.SmoothedRTT(), minToleranceDecay)))
	if r.h.pktThreshold >= maxPacketThreshold || r.h.lossDelayMin >= maxLossDelay {
		t.Fatalf("no decay after a step: %d, %v", r.h.pktThreshold, r.h.lossDelayMin)
	}
	r.h.decayTolerance(at.Add(10 * time.Second))
	if r.h.pktThreshold > packetThreshold+1 && r.h.pktThreshold != 0 {
		t.Fatalf("packet threshold after 10 s of quiet = %d, want back at the default", r.h.pktThreshold)
	}
	if r.h.lossDelayMin > 5*time.Millisecond {
		t.Fatalf("loss delay after 10 s of quiet = %v, want gone", r.h.lossDelayMin)
	}
}

// A burst of jitter must not slow the detection of real losses for good: with the raised tolerance a
// lost packet is only noticed after hundreds of milliseconds; after 10 s of clean line it is noticed as
// at the start, within 1.5 round trips.
func TestRealLossIsDetectedPromptlyAfterTheToleranceDecayed(t *testing.T) {
	const rtt = 30 * time.Millisecond
	// time threshold: the loss timer of a packet sent at s runs to s+lossDelay
	lossTimer := func(r *reorderRig, d time.Duration) time.Duration {
		b := r.h.appDataPackets.largestSent + 1
		r.send(b, d)
		r.send(b+1, d+time.Millisecond)
		r.send(b+2, d+2*time.Millisecond)
		// only the last one comes back: 1000 and 1001 are the suspects, by one packet (below the
		// packet threshold) so that only the loss timer can find them
		r.ack(d+rtt, wire.AckRange{Smallest: b + 2, Largest: b + 2})
		pnSpace := r.h.appDataPackets
		if pnSpace.lossTime.IsZero() {
			t.Fatal("no loss timer after a gap")
		}
		return pnSpace.lossTime.Sub(r.at(d))
	}

	burst := newReorderRig(t)
	burst.overtake(400, 200, 5*time.Second)
	if got := lossTimer(burst, 6*time.Second); got <= 3*rtt {
		t.Fatalf("setup: with the raised tolerance the loss timer is %v, want far above 1.5 RTT", got)
	}

	quiet := newReorderRig(t)
	quiet.overtake(400, 200, 5*time.Second)
	if got := lossTimer(quiet, 16*time.Second); got > rtt*3/2 {
		t.Fatalf("10 s after the burst the loss timer is %v, want at most 1.5 RTT = %v", got, rtt*3/2)
	}
	// and the packet threshold is back at the default: a packet overtaken by 3 is lost at once
	d := 17 * time.Second
	base := quiet.h.appDataPackets.largestSent + 1
	for i := protocol.PacketNumber(0); i < 4; i++ {
		quiet.send(base+i, d+time.Duration(i)*time.Millisecond)
	}
	before := quiet.fh.lost
	quiet.ack(d+rtt, wire.AckRange{Smallest: base + 3, Largest: base + 3})
	if quiet.fh.lost == before {
		t.Fatal("after the decay a packet overtaken by 3 is not declared lost at once")
	}
}

// A trickle of spurious losses that does not raise the tolerance must not hold its decay up.
func TestSpuriousLossesAtTheSameLevelDoNotPostponeTheDecay(t *testing.T) {
	r := newReorderRig(t)
	r.overtake(20, 10, 50*time.Millisecond)
	at := r.h.toleranceAt
	n := protocol.PacketNumber(21)
	for i := 0; i < 3; i++ { // the same overtaking again, at the same level
		d := 200*time.Millisecond + time.Duration(i)*110*time.Millisecond // all within one decay step
		for pn := n; pn < n+20; pn++ {
			r.send(pn, d+time.Duration(pn-n)*time.Millisecond)
		}
		r.ack(d+50*time.Millisecond, wire.AckRange{Smallest: n + 10, Largest: n + 19})
		r.send(n+20, d+80*time.Millisecond)
		r.ack(d+130*time.Millisecond, wire.AckRange{Smallest: n, Largest: n + 20})
		n += 21
	}
	if !r.h.toleranceAt.Equal(at) {
		t.Fatalf("the decay clock moved from %v to %v without the tolerance growing", at, r.h.toleranceAt)
	}
}

func TestDeleteManyRemovesOnlyTheNamedPackets(t *testing.T) {
	tr := newLostPacketTracker(16)
	for pn := protocol.PacketNumber(0); pn < 10; pn++ {
		tr.Add(pn, monotime.Now())
	}
	tr.DeleteMany([]protocol.PacketNumber{1, 4, 5, 9, 12})
	var got []protocol.PacketNumber
	for pn := range tr.All() {
		got = append(got, pn)
	}
	want := []protocol.PacketNumber{0, 2, 3, 6, 7, 8}
	if len(got) != len(want) {
		t.Fatalf("left %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("left %v, want %v", got, want)
		}
	}
}

// The decay clock is judged on the detector itself: a spurious loss that stays under the raised tolerance
// leaves the clock where it is, one that raises either bound moves it to now.
func TestDecayClockMovesOnlyWhenTheToleranceGrows(t *testing.T) {
	spurious := func(r *reorderRig, reordering protocol.PacketNumber, took, now time.Duration) {
		t.Helper()
		const pn = protocol.PacketNumber(5)
		r.h.appDataPackets.largestSent = pn + reordering
		r.h.lostPackets.Add(pn, r.at(0))
		ack := &wire.AckFrame{AckRanges: []wire.AckRange{{Smallest: pn, Largest: pn + reordering}}}
		r.h.detectSpuriousLosses(ack, r.at(took), r.at(now))
	}
	setup := func() (*reorderRig, monotime.Time) {
		r := newReorderRig(t)
		r.h.pktThreshold, r.h.lossDelayMin = 50, 100*time.Millisecond
		r.h.toleranceAt = r.at(10 * time.Millisecond)
		return r, r.h.toleranceAt
	}

	// within both bounds: the clock stays
	r, at := setup()
	spurious(r, 8, 30*time.Millisecond, 100*time.Millisecond)
	if !r.h.toleranceAt.Equal(at) {
		t.Fatalf("clock moved to %v on a spurious loss within the tolerance, want %v", r.h.toleranceAt, at)
	}
	if r.h.pktThreshold != 50 || r.h.lossDelayMin != 100*time.Millisecond {
		t.Fatalf("tolerance changed within its bounds: %d, %v", r.h.pktThreshold, r.h.lossDelayMin)
	}

	// the packet bound grows: the clock moves to now
	r, _ = setup()
	spurious(r, 70, 30*time.Millisecond, 100*time.Millisecond)
	if !r.h.toleranceAt.Equal(r.at(100*time.Millisecond)) || r.h.pktThreshold != 71 {
		t.Fatalf("packet bound raised to %d, clock %v: want 71 and now", r.h.pktThreshold, r.h.toleranceAt)
	}

	// the delay bound grows: the clock moves to now
	r, _ = setup()
	spurious(r, 8, 200*time.Millisecond, 250*time.Millisecond)
	if !r.h.toleranceAt.Equal(r.at(250*time.Millisecond)) || r.h.lossDelayMin != 225*time.Millisecond {
		t.Fatalf("delay raised to %v, clock %v: want 225ms and now", r.h.lossDelayMin, r.h.toleranceAt)
	}

	// the decay itself runs from that clock: one step after it the excess is halved, a step too early is not
	r, at = setup()
	step := max(toleranceDecayRTTs*r.h.rttStats.SmoothedRTT(), minToleranceDecay)
	r.h.decayTolerance(at.Add(step - time.Millisecond))
	if r.h.pktThreshold != 50 {
		t.Fatalf("decayed %v early", time.Millisecond)
	}
	r.h.decayTolerance(at.Add(step))
	if r.h.pktThreshold != packetThreshold+(50-packetThreshold)/2 || r.h.lossDelayMin != 50*time.Millisecond {
		t.Fatalf("after one step: %d, %v", r.h.pktThreshold, r.h.lossDelayMin)
	}
	if !r.h.toleranceAt.Equal(at.Add(step)) {
		t.Fatalf("clock after the step = %v, want %v", r.h.toleranceAt, at.Add(step))
	}
}
