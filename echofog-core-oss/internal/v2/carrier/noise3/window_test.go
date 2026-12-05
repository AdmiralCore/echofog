package noise3

import (
	"context"
	"io"
	mrand "math/rand/v2"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/quicx"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// A listener with a stream window holds that much of a stream nobody reads, then holds the sender
// back; the stream carries on once it is read.
func TestAnUnreadStreamStopsAtTheWindow(t *testing.T) {
	mk, pub := newMaskKey(t, time.Now())
	l, err := Listen("127.0.0.1:0", ListenerConfig{
		Keys:         []MaskKey{mk},
		Profile:      mustProfile(t),
		Rand:         mrand.New(mrand.NewPCG(1, 2)),
		StreamWindow: quicx.RelayStreamWindow,
	})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	type dialResult struct {
		c   mux.Carrier
		err error
	}
	ch := make(chan dialResult, 1)
	go func() {
		c, err := newClient(t).Dial(ctx, carrier.DialRequest{Card: cardWith(t, pub), Addr: noise3Addr(t, l, 1)})
		ch <- dialResult{c, err}
	}()
	server, err := l.Accept(ctx)
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	r := <-ch
	if r.err != nil {
		t.Fatalf("Dial: %v", r.err)
	}
	t.Cleanup(func() { _ = r.c.Close(); _ = server.Close() })
	cs, err := r.c.OpenStream(ctx)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}

	const total = 1 << 20
	sent := make([]byte, total)
	_ = cs.SetWriteDeadline(time.Now().Add(time.Second))
	n, err := cs.Write(sent)
	// A packet past the window may already be taken off the sender.
	if limit := quicx.RelayStreamWindow + 4<<10; err == nil || n > limit {
		t.Fatalf("%d bytes taken of a stream nobody reads (%v), want at most %d", n, err, limit)
	}

	ss, err := server.AcceptStream(ctx)
	if err != nil {
		t.Fatalf("AcceptStream: %v", err)
	}
	_ = cs.SetWriteDeadline(time.Now().Add(10 * time.Second))
	done := make(chan error, 1)
	go func() {
		_, err := cs.Write(sent[n:])
		done <- err
	}()
	_ = ss.SetReadDeadline(time.Now().Add(10 * time.Second))
	if got, err := io.ReadFull(ss, make([]byte, total)); err != nil {
		t.Fatalf("the stream stopped after %d of %d bytes: %v", got, total, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Write: %v", err)
	}
}
