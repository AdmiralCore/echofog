package mux

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// narrow is a carrier that takes datagrams of limit bytes at most, like a noise3 carrier does, and
// reports what it lost.
type narrow struct {
	Carrier
	limit atomic.Int64
	loss  atomic.Uint64
	maxIn atomic.Int64 // the longest datagram that reached the carrier
}

func (n *narrow) MaxDatagramSize() int { return int(n.limit.Load()) }
func (n *narrow) SendDatagram(d []byte) error {
	if len(d) > n.MaxDatagramSize() {
		return ErrDatagramTooLarge
	}
	if int64(len(d)) > n.maxIn.Load() {
		n.maxIn.Store(int64(len(d)))
	}
	return n.Carrier.SendDatagram(d)
}
func (n *narrow) DatagramLoss() DatagramLoss { return DatagramLoss{QueueFull: n.loss.Load()} }

// narrowPair is sessionPair whose side A sends through a narrow carrier.
func narrowPair(t testing.TB, sealed bool, limit int) (*pair, *narrow) {
	t.Helper()
	nr := &narrow{}
	nr.limit.Store(int64(limit))
	pr := sessionPair(t, sealed, nil)
	// side A's carrier is the one its session was started on; swap the path's carrier for the narrow one
	pr.a.mu.Lock()
	for _, p := range pr.a.paths {
		nr.Carrier = p.carrier
		p.carrier = nr
	}
	pr.a.mu.Unlock()
	return pr, nr
}

// The room a session datagram of a type has on a path is what the carrier takes minus the datagram
// type byte and, on a sealed path, the seal; the largest payload fits exactly and one byte more is
// refused with an error (STREAM-FIX-1).
func TestMaxDatagramViaIsWhatTheCarrierTakesMinusTheWrapping(t *testing.T) {
	for _, sealed := range []bool{false, true} {
		const limit = 1064
		pr, nr := narrowPair(t, sealed, limit)
		room := pr.a.MaxDatagramVia(PathDirect, frame.DgramCallVideo)
		if room <= 0 || room >= limit {
			t.Fatalf("sealed=%v: room = %d, want 1..%d", sealed, room, limit-1)
		}
		if err := pr.a.SendDatagramVia(PathDirect, frame.DgramCallVideo, make([]byte, room)); err != nil {
			t.Fatalf("sealed=%v: a payload of the room (%d bytes) is refused: %v", sealed, room, err)
		}
		if got := nr.maxIn.Load(); got != limit {
			t.Fatalf("sealed=%v: the datagram of the largest payload is %d bytes on the carrier, want exactly %d", sealed, got, limit)
		}
		if err := pr.a.SendDatagramVia(PathDirect, frame.DgramCallVideo, make([]byte, room+1)); !errors.Is(err, ErrDatagramTooLarge) {
			t.Fatalf("sealed=%v: one byte more: %v, want ErrDatagramTooLarge", sealed, err)
		}
		d, err := pr.b.ReceiveDatagram(ctxT(t))
		if err != nil || len(d.Payload) != room {
			t.Fatalf("sealed=%v: the peer got %d bytes (%v), want %d", sealed, len(d.Payload), err, room)
		}
	}
}

func TestMaxDatagramViaFollowsALimitThatFalls(t *testing.T) {
	pr, nr := narrowPair(t, false, 1064)
	before := pr.a.MaxDatagramVia(PathDirect, frame.DgramCallVideo)
	nr.limit.Store(900)
	after := pr.a.MaxDatagramVia(PathDirect, frame.DgramCallVideo)
	if after != before-164 {
		t.Fatalf("room after the limit fell by 164: %d -> %d", before, after)
	}
}

func TestMaxDatagramViaWithoutAPathOfTheKindIsZero(t *testing.T) {
	pr, _ := narrowPair(t, false, 1064)
	if got := pr.a.MaxDatagramVia(PathRelay, frame.DgramCallVideo); got != 0 {
		t.Fatalf("room on a relay path the session does not have = %d, want 0", got)
	}
}

// A datagram the session could not send because it is too large is counted, and so is what the
// carriers lost inside; the carriers' losses stay counted after the path is gone (STREAM-FIX-1, F5).
func TestTooLargeAndCarrierLossesAreInTheSessionStats(t *testing.T) {
	pr, nr := narrowPair(t, false, 1000)
	room := pr.a.MaxDatagramVia(PathDirect, frame.DgramCallVideo)
	for i := 0; i < 3; i++ {
		if err := pr.a.SendDatagramVia(PathDirect, frame.DgramCallVideo, make([]byte, room+1)); !errors.Is(err, ErrDatagramTooLarge) {
			t.Fatalf("err = %v", err)
		}
	}
	nr.loss.Store(7)
	st := pr.a.Stats()
	if st.DatagramsTooLarge != 3 {
		t.Fatalf("DatagramsTooLarge = %d, want 3", st.DatagramsTooLarge)
	}
	if st.CarrierDatagramsLost != 7 {
		t.Fatalf("CarrierDatagramsLost = %d, want 7", st.CarrierDatagramsLost)
	}
	_, e := bindNewPath(t, pr, false) // a second path, so the session outlives the first
	_ = e
	pr.path0.ca.Close()
	waitFor(t, func() bool { return pr.a.PathKinds()[PathDirect] == 1 })
	if got := pr.a.Stats().CarrierDatagramsLost; got != 7 {
		t.Fatalf("after the path is gone CarrierDatagramsLost = %d, want 7", got)
	}
}
