package chat

import (
	"context"
	"errors"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// bundleOnce asks one BUNDLE_GET on a fresh stream and says whether the answer came.
func bundleOnce(t *testing.T, s *Server, p Peer) bool {
	t.Helper()
	st := newStream()
	body, err := objects.Marshal(&chatpb.BundleGet{Req: 1})
	if err != nil {
		t.Fatal(err)
	}
	st.in <- frame.Frame{Type: FrameBundleGet, Payload: body}
	close(st.in)
	s.Handle(context.Background(), p, st)
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.out) == 1 && st.out[0].Type == FrameBundle
}

func TestReachBundleOverRelayedPassSession(t *testing.T) {
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	s := New(Config{Bundles: &bundler{}, Now: c.Now})
	sess := func(i byte, key string) Peer {
		return Peer{SID: [16]byte{i}, Path: mux.PathRelay, PassKey: key}
	}
	if bundleOnce(t, s, sess(1, "")) {
		t.Fatal("a relayed session without a pass is answered")
	}
	// 2 a minute per pass, whatever the session
	if !bundleOnce(t, s, sess(2, "a")) || !bundleOnce(t, s, sess(2, "a")) {
		t.Fatal("a pass session is refused")
	}
	if bundleOnce(t, s, sess(2, "a")) {
		t.Fatal("the third request of a session within a minute")
	}
	if bundleOnce(t, s, sess(3, "a")) {
		t.Fatal("a new session resets the quota of the pass")
	}
	if !bundleOnce(t, s, sess(4, "b")) {
		t.Fatal("another pass has its own quota")
	}
	// 20 a day per pass
	sent := 2
	for i := 0; sent < PassBundlePerDay; i++ {
		c.Add(time.Minute + time.Second)
		for j := 0; j < 2 && sent < PassBundlePerDay; j++ {
			if !bundleOnce(t, s, sess(byte(10+i), "a")) {
				t.Fatalf("refused at %d of the day", sent)
			}
			sent++
		}
	}
	c.Add(time.Hour)
	if bundleOnce(t, s, sess(200, "a")) {
		t.Fatal("the 21st request of a pass in a day")
	}
	c.Add(24 * time.Hour)
	if !bundleOnce(t, s, sess(201, "a")) {
		t.Fatal("the next day the pass asks again")
	}
	// a direct session needs no pass, as before
	if !bundleOnce(t, s, Peer{SID: [16]byte{250}, Path: mux.PathDirect}) {
		t.Fatal("a direct session is refused")
	}
}

// A BUNDLE_GET that never reached the device (no stream to it) starts no pause: otherwise a device
// whose way was not known yet would not be asked for five minutes, and without its prekeys no
// session with it comes up to end the pause.
func TestReachBundleNotSentStartsNoPause(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.dhtDown = true
	link := &StreamLink{Open: func(context.Context, [32]byte) (Stream, error) { return nil, errors.New("no way yet") }}
	e.bundle = func(dev [32]byte) ([]byte, error) { return link.Bundle(context.Background(), dev) }
	d := e.dirFor(a.self.Node)
	for i := 0; i < 3; i++ {
		_, _ = d.Resolve(context.Background(), b.self.Node)
	}
	if _, bn := e.calls(); bn != 3 {
		t.Fatalf("%d tries of a request that never left, want one for each lookup", bn)
	}
}

// A way to the recipient appeared (a session with it, or with the entry node): what waits is tried
// at once and its pauses start over (drafts/reach-card.md §5.1).
func TestReachRetryNowEndsThePause(t *testing.T) {
	w := newWorld(t)
	a, b, c := w.newPeer(), w.newPeer(), w.newPeer()
	w.down[b.self.Device], w.down[c.self.Device] = true, true
	w.mailDown = true
	w.send(a, b, "x")
	w.send(a, c, "y")
	w.tick(a)
	for i := 0; i < 3; i++ { // the pauses have grown to 45 s
		w.clock.Add(time.Minute)
		w.tick(a)
	}
	n := len(w.sent)
	a.svc.RetryNow(&b.self.Node)
	w.tick(a)
	if len(w.sent) != n+1 {
		t.Fatalf("%d attempts after a way to b appeared, want the item to b only", len(w.sent)-n)
	}
	w.clock.Add(3 * time.Second)
	w.tick(a)
	if len(w.sent) != n+2 {
		t.Fatal("the pauses did not start over")
	}
	a.svc.RetryNow(nil)
	w.tick(a)
	if len(w.sent) != n+4 {
		t.Fatalf("%d attempts after the entry node came back, want both items", len(w.sent)-n-2)
	}
}
