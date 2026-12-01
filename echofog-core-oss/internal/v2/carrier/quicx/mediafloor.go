package quicx

import (
	"sync"
	"sync/atomic"
	"time"

	qc "github.com/apernet/quic-go/congestion"
	"github.com/apernet/quic-go/monotime"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// Media rides DATAGRAM frames, which the transport sends under the connection's congestion window. A
// loss-driven window cannot tell a lost packet from a late one: on a line with 2 % random loss or with
// jitter it collapses to a couple of packets and holds a 12 Mbit/s stream at the floor, however the
// controller is tuned (STREAM-FIX-2 and STREAM-INV-3 measured it). The call layer already runs its own
// rate control, from loss and NACK feedback, and it is what decides how much media to offer.
//
// mediaFloor wraps the connection's controller and lets the window and the pacing never fall below what
// the local side is offering as datagrams right now. Bounds:
//   - the floor is the datagram rate this side itself offered, never anything the peer says: the peer
//     can only lower it, by not receiving (the call layer then offers less);
//   - it is capped at maxFloorRate, whatever is offered;
//   - it is zero within about ten seconds of the last datagram (halving per 250 ms slot, nothing below 1 kB/s), so a connection that stops
//     sending media is back under the controller alone;
//   - the controller underneath still sees every ack and loss and still rules streams and any
//     traffic beyond the floor.
const (
	// maxFloorRate is the highest rate the floor can hold, in bytes per second (64 Mbit/s): above the
	// 4K60 preset, far below what could harm a path.
	maxFloorRate = 64 * 1000 * 1000 / 8
	// floorWindowRTTs is how many round trips of the offered rate the window may hold in flight.
	floorWindowRTTs = 2
	// minFloorRTT keeps a very short measured round trip from making the window smaller than a burst.
	minFloorRTT = 30 * time.Millisecond
	// floorHeadroom is how much more than the offered rate the floor allows, so that acknowledgements,
	// a little stream traffic and the bursts of a frame do not push media below what is offered.
	floorHeadroom = 1.25
	// minFloorBytes is the offered rate (bytes per second) below which there is no floor at all.
	minFloorBytes = 1000
	// rateSlot is the length of the slots the offered rate is averaged over.
	rateSlot = 250 * time.Millisecond
	// floorBurst is how many full packets the floor pacer lets out at once.
	floorBurst = 12
)

// offeredRate measures the datagram bytes per second offered by the local side: an average over slots of
// rateSlot that halves for every slot without a datagram.
type offeredRate struct {
	mu      sync.Mutex
	slotAt  time.Time
	bytes   int
	rate    float64 // bytes per second
	started bool
}

// add counts n offered bytes at now.
func (o *offeredRate) add(n int, now time.Time) {
	o.mu.Lock()
	o.roll(now)
	o.bytes += n
	o.mu.Unlock()
}

// get returns the offered rate at now.
func (o *offeredRate) get(now time.Time) float64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.roll(now)
	return min(o.rate, maxFloorRate)
}

func (o *offeredRate) roll(now time.Time) {
	if !o.started {
		o.started, o.slotAt = true, now
		return
	}
	for n := 0; now.Sub(o.slotAt) >= rateSlot; n++ {
		o.rate = 0.5*o.rate + 0.5*float64(o.bytes)/rateSlot.Seconds()
		o.bytes = 0
		if o.rate < minFloorBytes { // gone: never leave a vanishing rate that overflows the pacer's wait
			o.rate = 0
		}
		o.slotAt = o.slotAt.Add(rateSlot)
		if n >= 16 { // a long gap: everything has decayed
			o.rate, o.slotAt = 0, now
			break
		}
	}
}

// mediaFloor is the controller wrapper described above. It implements qc.CongestionControlEx.
type mediaFloor struct {
	inner qc.CongestionControl
	ex    qc.CongestionControlEx // inner when it takes the extended events
	rtt   qc.RTTStatsProvider
	offer *offeredRate
	now   func() time.Time

	mu     sync.Mutex // the pacer: callbacks of the connection and the carrier come from different goroutines
	tokens float64
	last   monotime.Time
	size   atomic.Int64 // the connection's datagram size, bytes

	seenCwnd, seenInflight, seenLost atomic.Uint64 // snapshot
	seenRTT                          atomic.Int64
}

var _ qc.CongestionControlEx = (*mediaFloor)(nil)

// snapshot is what the statistics of a call read of the connection: kept from the controller's own
// callbacks, as the controller under it is not safe to ask from another goroutine.
func (f *mediaFloor) snapshot() mux.CarrierStats {
	return mux.CarrierStats{CwndBytes: f.seenCwnd.Load(), InflightBytes: f.seenInflight.Load(), LostPackets: f.seenLost.Load(),
		RTT: time.Duration(f.seenRTT.Load())}
}

// note keeps what is in flight and the window as they are now.
func (f *mediaFloor) note(inFlight qc.ByteCount) {
	f.seenInflight.Store(uint64(max(0, inFlight)))
	f.seenCwnd.Store(uint64(max(0, f.GetCongestionWindow())))
	if f.rtt != nil {
		f.seenRTT.Store(int64(f.rtt.SmoothedRTT()))
	}
}

func newMediaFloor(inner qc.CongestionControl, offer *offeredRate) *mediaFloor {
	f := &mediaFloor{inner: inner, offer: offer, now: time.Now}
	f.size.Store(1200)
	f.ex, _ = inner.(qc.CongestionControlEx)
	return f
}

func (f *mediaFloor) SetRTTStatsProvider(p qc.RTTStatsProvider) {
	f.rtt = p
	f.inner.SetRTTStatsProvider(p)
}

// floorRate is the rate the floor holds now, bytes per second.
func (f *mediaFloor) floorRate() float64 {
	return min(f.offer.get(f.now())*floorHeadroom, maxFloorRate)
}

// floorWindow is the bytes in flight the floor lets through.
func (f *mediaFloor) floorWindow() qc.ByteCount {
	r := f.floorRate()
	if r <= 0 {
		return 0
	}
	rtt := minFloorRTT
	if f.rtt != nil {
		rtt = max(rtt, f.rtt.SmoothedRTT())
	}
	return qc.ByteCount(r*rtt.Seconds()*floorWindowRTTs) + 2*qc.ByteCount(f.size.Load())
}

func (f *mediaFloor) CanSend(inFlight qc.ByteCount) bool {
	return f.inner.CanSend(inFlight) || inFlight < f.floorWindow()
}

// refill brings the pacer's tokens up to now.
func (f *mediaFloor) refill(now monotime.Time, rate float64) {
	if f.last.IsZero() {
		f.last, f.tokens = now, float64(floorBurst*f.size.Load())
		return
	}
	if d := now.Sub(f.last); d > 0 {
		f.tokens = min(f.tokens+rate*d.Seconds(), float64(floorBurst*f.size.Load()))
		f.last = now
	}
}

func (f *mediaFloor) HasPacingBudget(now monotime.Time) bool {
	if f.inner.HasPacingBudget(now) {
		return true
	}
	rate := f.floorRate()
	if rate <= 0 {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refill(now, rate)
	return f.tokens >= float64(f.size.Load())
}

func (f *mediaFloor) TimeUntilSend(inFlight qc.ByteCount) monotime.Time {
	at := f.inner.TimeUntilSend(inFlight)
	rate := f.floorRate()
	if rate <= 0 {
		return at
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	now := monotime.Now()
	f.refill(now, rate)
	if f.tokens >= float64(f.size.Load()) {
		return now
	}
	wait := min(time.Duration((float64(f.size.Load())-f.tokens)/rate*float64(time.Second)), rateSlot)
	mine := now.Add(max(wait, 0))
	if at.IsZero() || mine.Before(at) {
		return mine
	}
	return at
}

func (f *mediaFloor) OnPacketSent(t monotime.Time, inFlight qc.ByteCount, pn qc.PacketNumber, n qc.ByteCount, retransmittable bool) {
	f.inner.OnPacketSent(t, inFlight, pn, n, retransmittable)
	defer f.note(inFlight)
	if rate := f.floorRate(); rate > 0 {
		f.mu.Lock()
		f.refill(t, rate)
		f.tokens = max(f.tokens-float64(n), -float64(floorBurst*f.size.Load()))
		f.mu.Unlock()
	}
}

func (f *mediaFloor) MaybeExitSlowStart() { f.inner.MaybeExitSlowStart() }
func (f *mediaFloor) OnPacketAcked(pn qc.PacketNumber, acked, prior qc.ByteCount, t monotime.Time) {
	f.inner.OnPacketAcked(pn, acked, prior, t)
}
func (f *mediaFloor) OnCongestionEvent(pn qc.PacketNumber, lost, prior qc.ByteCount) {
	f.inner.OnCongestionEvent(pn, lost, prior)
	if f.ex == nil && lost > 0 {
		f.seenLost.Add(1)
	}
}
func (f *mediaFloor) OnCongestionEventEx(prior qc.ByteCount, t monotime.Time, acked []qc.AckedPacketInfo, lost []qc.LostPacketInfo) {
	if f.ex != nil {
		f.ex.OnCongestionEventEx(prior, t, acked, lost)
	}
	left := prior
	for _, a := range acked {
		left -= a.BytesAcked
	}
	for _, l := range lost {
		left -= l.BytesLost
	}
	f.seenLost.Add(uint64(len(lost)))
	f.note(left)
}
func (f *mediaFloor) OnRetransmissionTimeout(retransmitted bool) {
	f.inner.OnRetransmissionTimeout(retransmitted)
}
func (f *mediaFloor) SetMaxDatagramSize(n qc.ByteCount) {
	f.size.Store(int64(n))
	f.inner.SetMaxDatagramSize(n)
}
func (f *mediaFloor) InSlowStart() bool { return f.inner.InSlowStart() }
func (f *mediaFloor) InRecovery() bool  { return f.inner.InRecovery() }
func (f *mediaFloor) GetCongestionWindow() qc.ByteCount {
	return max(f.inner.GetCongestionWindow(), f.floorWindow())
}
