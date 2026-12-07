package chat

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func has(p *peer, s string) (n int) {
	for _, t := range p.texts() {
		if t == s {
			n++
		}
	}
	return n
}

// B starts again with nothing (an installation made anew): A's letters, sent over the old session, get through after B
// has started a new one, once each.
func TestALostSessionIsStartedAnewAndTheLettersArrive(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.send(a, b, "hello")
	w.tick(a, b, a, b)
	w.send(b, a, "hi")
	w.tick(b, a, b, a)
	if has(b, "hello") != 1 || has(a, "hi") != 1 {
		t.Fatalf("no talk to begin with: %v %v", a.texts(), b.texts())
	}
	// B is installed anew with the same keys: nothing of the sessions is left
	b.close()
	if err := os.RemoveAll(filepath.Join(b.dir, "v2")); err != nil {
		t.Fatal(err)
	}
	b.open()
	renewed := 0
	b.svc.cfg.Events.Renewed = func([32]byte) { renewed++ }
	letters := []string{"one", "two", "three", "four"}
	for _, s := range letters {
		w.send(a, b, s)
	}
	for i := 0; i < 20; i++ {
		w.tick(a, b)
		w.clock.Add(20 * time.Second)
	}
	for _, s := range letters {
		if has(b, s) != 1 {
			t.Fatalf("%q arrived %d times (%v)", s, has(b, s), b.texts())
		}
	}
	if renewed != 1 {
		t.Fatalf("the host was told %d times that the session was started anew", renewed)
	}
}

// Letters nobody is authenticated for start nothing, however many.
func TestStrangersCannotStartASessionAnew(t *testing.T) {
	w := newWorld(t)
	a, b, c := w.newPeer(), w.newPeer(), w.newPeer()
	for i := 0; i < 10; i++ {
		env := craft(t, b, a, a.self.Account, a.self.DeviceKey, []byte("some ratchet bytes of enough length to parse...."), false)
		// a stranger's session names a contact in the envelope
		b.svc.Receive(WithSessionPeer(context.Background(), c.self.Node, c.self.Device), env)
		b.svc.Receive(context.Background(), env)
	}
	if st := b.svc.Stats(); st.Outbox != 0 {
		t.Fatalf("%d sessions started anew", st.Outbox)
	}
}

// A stranger on its own session, with its own account, starts nothing; neither does a host with no way to tell.
func TestOnlyAContactHasItsSessionStartedAnew(t *testing.T) {
	for name, renews := range map[string]func([32]byte) bool{"stranger": func([32]byte) bool { return false }, "nobody to ask": nil} {
		w := newWorld(t)
		a, b := w.newPeer(), w.newPeer()
		w.renews = renews
		if renews == nil {
			b.svc.cfg.Renews = nil
		}
		for i := 0; i < 10; i++ {
			env := craft(t, b, a, a.self.Account, a.self.DeviceKey, []byte("some ratchet bytes of enough length to parse...."), false)
			b.svc.Receive(WithSessionPeer(context.Background(), a.self.Node, a.self.Device), env)
		}
		if st := b.svc.Stats(); st.Outbox != 0 {
			t.Fatalf("%s: %d sessions started anew", name, st.Outbox)
		}
	}
}

// B comes back from a copy older than twenty letters of both ways: A's next letters still get through, once each.
func TestAProfileRestoredFromAnOldCopyCatchesUp(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	run := func() {
		for i := 0; i < 3; i++ {
			w.tick(a, b)
			w.clock.Add(20 * time.Second)
		}
	}
	w.send(a, b, "hello")
	run()
	w.send(b, a, "hi")
	run()
	b.close()
	old := t.TempDir()
	if err := os.CopyFS(old, os.DirFS(filepath.Join(b.dir, "v2"))); err != nil {
		t.Fatal(err)
	}
	b.open()
	for i := 0; i < 10; i++ { // each way, so the ratchet moves on
		w.send(a, b, "a"+strconv.Itoa(i))
		run()
		w.send(b, a, "b"+strconv.Itoa(i))
		run()
	}
	b.close()
	if err := os.RemoveAll(filepath.Join(b.dir, "v2")); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(b.dir, "v2"), os.DirFS(old)); err != nil {
		t.Fatal(err)
	}
	b.open()
	b.inbox = nil
	letters := []string{"one", "two", "three", "four"}
	for _, s := range letters {
		w.send(a, b, s)
	}
	for i := 0; i < 20; i++ {
		w.tick(a, b)
		w.clock.Add(20 * time.Second)
	}
	for _, s := range letters {
		if has(b, s) != 1 {
			t.Fatalf("%q arrived %d times (%v)", s, has(b, s), b.texts())
		}
	}
}

// However many letters fail, the session is started anew once in ten minutes.
func TestASessionIsStartedAnewOnceInTenMinutes(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	fail := func(n int) {
		for i := 0; i < n; i++ {
			env := craft(t, b, a, a.self.Account, a.self.DeviceKey, []byte("some ratchet bytes of enough length to parse...."), false)
			b.svc.Receive(WithSessionPeer(context.Background(), a.self.Node, a.self.Device), env)
		}
	}
	fail(12)
	if st := b.svc.Stats(); st.Outbox != 1 {
		t.Fatalf("%d sessions started anew, want 1", st.Outbox)
	}
	w.clock.Add(failWindow)
	fail(3)
	if st := b.svc.Stats(); st.Outbox != 2 {
		t.Fatalf("%d after ten minutes, want 2", st.Outbox)
	}
}
