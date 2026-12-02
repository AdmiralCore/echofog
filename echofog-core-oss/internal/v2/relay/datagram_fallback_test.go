package relay

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// attachedSession runs A's handshake with B inside a stream circuit that has a datagram circuit
// attached at both ends.
func attachedSession(t *testing.T, w *world, a, b *side) (aEst, bEst *session.Established, da, db *DatagramCircuit) {
	t.Helper()
	ctx := w.ctx
	da, err := DialDatagram(ctx, a.open, a.hub, func(typ uint64, p []byte) error { return a.toR.SendDatagram(typ, p) }, w.rNode, b.node, ConnectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	inD := <-b.in
	circ, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	inS := <-b.in
	circ.AttachDatagrams(da)
	inS.Stream.AttachDatagrams(inD.Datagram)
	binder := mux.NewBinder()
	accepted := make(chan *session.Established, 1)
	go func() {
		est, err := session.Accept(ctx, &oneListener{c: inS.Stream}, session.AcceptConfig{
			Local: b.n.local(true), Kind: mux.PathRelay, Binder: binder})
		if err != nil {
			t.Error(err)
		}
		accepted <- est
	}()
	aEst, err = session.Dial(ctx, b.n.verified(), carrier.Attempt{Kind: carrier.AttemptCarrier}, a.n.local(false),
		session.WithCarrier(circ), session.WithPathKind(mux.PathRelay))
	if err != nil {
		t.Fatal(err)
	}
	bEst = <-accepted
	t.Cleanup(func() { _ = aEst.Session.Close(); _ = bEst.Session.Close() })
	return aEst, bEst, da, inD.Datagram
}

func recvWithin(t *testing.T, s *mux.Session, want string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	d, err := s.ReceiveDatagram(ctx)
	if err != nil || string(d.Payload) != want {
		t.Fatalf("got %q, %v; want %q", d.Payload, err, want)
	}
}

// When the datagram circuit ends, the path goes on over its stream: media sent after that arrives, in
// both directions, and the session does not end.
func TestCircuitFallsBackToItsStreamWhenTheDatagramCircuitEnds(t *testing.T) {
	w := newWorld(t, ServerConfig{})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	aEst, bEst, da, _ := attachedSession(t, w, a, b)

	if err := aEst.Session.SendDatagram(frame.DgramCallAudio, []byte("on the datagram circuit")); err != nil {
		t.Fatal(err)
	}
	recvWithin(t, bEst.Session, "on the datagram circuit")
	forwarded := w.srv.Stats().Forwarded.Load()

	da.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := aEst.Session.SendDatagram(frame.DgramCallAudio, []byte("A on the stream")); err != nil {
			t.Fatalf("send after the datagram circuit ended: %v", err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		d, err := bEst.Session.ReceiveDatagram(ctx)
		cancel()
		if err == nil && string(d.Payload) == "A on the stream" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("what A sent after its datagram circuit ended did not arrive")
		}
	}
	// B learns that its circuit ended a moment after A did: until then what it sends goes to a circuit
	// the relay no longer has
	deadline = time.Now().Add(3 * time.Second)
	for {
		if err := bEst.Session.SendDatagram(frame.DgramCallAudio, []byte("B on the stream")); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		d, err := aEst.Session.ReceiveDatagram(ctx)
		cancel()
		if err == nil && string(d.Payload) == "B on the stream" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("what B sent after the datagram circuit ended did not arrive")
		}
	}
	if w.srv.Stats().Forwarded.Load() != forwarded {
		t.Fatal("datagrams still travelled on the ended datagram circuit")
	}
	if aEst.Session.Err() != nil || bEst.Session.Err() != nil {
		t.Fatalf("a session ended: %v %v", aEst.Session.Err(), bEst.Session.Err())
	}
}

// A path that sends on its stream is heard while its peer still holds a datagram circuit: both
// sources are read.
func TestCircuitHearsAPeerThatSendsOnTheStream(t *testing.T) {
	w := newWorld(t, ServerConfig{})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	aEst, bEst, _, db := attachedSession(t, w, a, b)
	// A falls back at once (it has no circuit), B keeps its own
	aCirc, _ := aEst.Session.CarrierOfPath(0)
	if c, ok := aCirc.(*Circuit); ok {
		c.mu.Lock()
		c.dgrams = nil
		c.mu.Unlock()
	} else {
		t.Fatalf("A's path is %T", aCirc)
	}
	_ = db
	if err := aEst.Session.SendDatagram(frame.DgramCallAudio, []byte("by stream to a node with a datagram circuit")); err != nil {
		t.Fatal(err)
	}
	recvWithin(t, bEst.Session, "by stream to a node with a datagram circuit")
}
