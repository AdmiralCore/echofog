package mux

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// A key frame of a 4K stream is a few hundred datagrams within milliseconds, and the consumer
// may be busy for a moment. The receive queues must hold such a burst without a drop (F7,
// STREAM-FIX-6).
const burstDatagrams = 1500

func burstPayload() []byte { return make([]byte, 1100) }

func TestConnReceiveQueueHoldsABurstOf1500(t *testing.T) {
	c, s := connPair(t, ConnConfig{}, ConnConfig{})
	d := frame.AppendDatagram(nil, frame.DgramCallVideo, burstPayload())
	for i := 0; i < burstDatagrams; i++ {
		if err := c.SendDatagram(d); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(s.dgramIn) < burstDatagrams && s.Stats().DatagramsDroppedIn == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := s.Stats().DatagramsDroppedIn; got != 0 {
		t.Fatalf("receive queue dropped %d of %d datagrams of a burst nobody read yet", got, burstDatagrams)
	}
	if got := c.Stats().DatagramsDroppedOut; got != 0 {
		t.Fatalf("send queue dropped %d of %d datagrams of a burst", got, burstDatagrams)
	}
	if got := len(s.dgramIn); got != burstDatagrams {
		t.Fatalf("queued %d datagrams, want %d", got, burstDatagrams)
	}
}

func TestSessionReceiveQueueHoldsABurstOf1500(t *testing.T) {
	pr := sessionPair(t, false, nil)
	for i := 0; i < burstDatagrams; i++ {
		if err := pr.a.SendDatagramVia(PathDirect, frame.DgramCallVideo, burstPayload()); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(pr.b.dgrams) < burstDatagrams && pr.b.Stats().DatagramsDropped == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := pr.b.Stats().DatagramsDropped; got != 0 {
		t.Fatalf("session dropped %d of %d datagrams of a burst nobody read yet", got, burstDatagrams)
	}
	ctx := ctxT(t)
	for i := 0; i < burstDatagrams; i++ {
		if _, err := pr.b.ReceiveDatagram(ctx); err != nil {
			t.Fatalf("datagram %d of the burst: %v", i, err)
		}
	}
}

// The queue is bounded by bytes, not only by count: with a small byte ceiling a burst of
// full-size datagrams is cut at the ceiling, the rest is counted as dropped by bytes, and the
// session stays alive.
func TestSessionReceiveQueueIsBoundedByBytes(t *testing.T) {
	const ceiling = 8 << 10
	pr := sessionPair(t, false, func(a, b *Config) {
		b.DatagramQueue = 4096
		b.DatagramQueueBytes = ceiling
	})
	const sent = 100
	for i := 0; i < sent; i++ {
		if err := pr.a.SendDatagramVia(PathDirect, frame.DgramCallVideo, burstPayload()); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for uint64(len(pr.b.dgrams))+pr.b.Stats().DatagramsDropped < sent && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	st := pr.b.Stats()
	queued := 0
	for len(pr.b.dgrams) > 0 {
		d := <-pr.b.dgrams
		queued += len(d.Payload)
	}
	if queued > ceiling {
		t.Fatalf("queued %d bytes, the ceiling is %d", queued, ceiling)
	}
	if st.DatagramsDroppedBytes == 0 || st.DatagramsDropped != st.DatagramsDroppedBytes {
		t.Fatalf("dropped %d, dropped by the byte ceiling %d: every drop here is a byte-ceiling drop and must be counted", st.DatagramsDropped, st.DatagramsDroppedBytes)
	}
	if pr.a.Err() != nil || pr.b.Err() != nil {
		t.Fatal("dropping datagrams closed the session")
	}
}

// After the consumer reads, the byte budget is free again.
func TestSessionByteCeilingIsReleasedByReading(t *testing.T) {
	pr := sessionPair(t, false, func(a, b *Config) {
		b.DatagramQueue = 4096
		b.DatagramQueueBytes = 4 << 10
	})
	ctx := ctxT(t)
	for round := 0; round < 5; round++ {
		for i := 0; i < 3; i++ {
			if err := pr.a.SendDatagramVia(PathDirect, frame.DgramCallVideo, burstPayload()); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i < 3; i++ {
			if _, err := pr.b.ReceiveDatagram(ctx); err != nil {
				t.Fatalf("round %d datagram %d: %v", round, i, err)
			}
		}
	}
	if got := pr.b.Stats().DatagramsDropped; got != 0 {
		t.Fatalf("dropped %d datagrams although the consumer kept up", got)
	}
}

// The connection-level queue has the byte ceiling too.
func TestConnReceiveQueueIsBoundedByBytes(t *testing.T) {
	const ceiling = 8 << 10
	c, s := connPair(t, ConnConfig{}, ConnConfig{DatagramQueue: 4096, DatagramQueueBytes: ceiling})
	d := frame.AppendDatagram(nil, frame.DgramCallVideo, burstPayload())
	const sent = 100
	for i := 0; i < sent; i++ {
		if err := c.SendDatagram(d); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for uint64(len(s.dgramIn))+s.Stats().DatagramsDroppedIn < sent && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	st := s.Stats()
	queued := 0
	for len(s.dgramIn) > 0 {
		queued += len(<-s.dgramIn)
	}
	if queued > ceiling {
		t.Fatalf("queued %d bytes, the ceiling is %d", queued, ceiling)
	}
	if st.DatagramsDroppedBytes == 0 || st.DatagramsDroppedIn != st.DatagramsDroppedBytes {
		t.Fatalf("dropped %d, by the byte ceiling %d", st.DatagramsDroppedIn, st.DatagramsDroppedBytes)
	}
	if l := s.DatagramLoss(); l.RecvFull != st.DatagramsDroppedIn {
		t.Fatalf("DatagramLoss.RecvFull = %d, want %d", l.RecvFull, st.DatagramsDroppedIn)
	}
}
