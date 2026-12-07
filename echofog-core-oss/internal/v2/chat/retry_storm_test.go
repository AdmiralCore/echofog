package chat

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// 200 letters wait when the network comes back: they do not all go in the first second, and all of
// them go soon after, in the order they were sent.
func TestAReturnedNetworkDoesNotSendEverythingAtOnce(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.down[b.self.Device], w.mailDown = true, true
	for range 200 {
		w.send(a, b, "queued")
	}
	w.tick(a)
	a.svc.Wait()
	w.clock.Add(time.Hour)
	w.mu.Lock()
	w.down[b.self.Device] = false
	w.mu.Unlock()
	a.svc.RetryNow(nil)
	pass := func() {
		w.tick(a)
		a.svc.Wait()
	}
	pass()
	w.clock.Add(time.Second)
	pass()
	if n := len(b.texts()); n > 80 || n == 0 {
		t.Fatalf("%d of 200 went in the first second", n)
	}
	for range 10 {
		w.clock.Add(time.Second)
		pass()
	}
	if n := len(b.texts()); n != 200 {
		t.Fatalf("%d of 200 went within 11 seconds", n)
	}
}

// An account nobody knows: the pause grows to five minutes, and the journal says why once, not at
// every attempt.
func TestAnUnknownRecipientIsTriedEverMoreRarelyAndSaidOnce(t *testing.T) {
	var out bytes.Buffer
	w := newWorld(t)
	w.tune = func(sc *ServiceConfig) { sc.Log = slog.New(slog.NewTextHandler(&out, nil)) }
	a := w.newPeer()
	w.tune = nil
	nobody := [32]byte{9}
	if _, err := a.svc.Send(t.Context(), nobody, text("to nobody")); err != nil {
		t.Fatal(err)
	}
	asked := func() int { w.mu.Lock(); defer w.mu.Unlock(); return w.resolves[nobody] }
	for range 3600 {
		w.tick(a)
		a.svc.Wait()
		w.clock.Add(time.Second)
	}
	// 2, 5, 15, 45, 60, 60 s, then every five minutes: about 18 tries in an hour, not 62
	if n := asked(); n < 10 || n > 24 {
		t.Fatalf("%d lookups in an hour", n)
	}
	if n := strings.Count(out.String(), "no-directory-answer"); n != 1 {
		t.Fatalf("the reason was written %d times", n)
	}
	if n := strings.Count(out.String(), "state=retry"); n > 1 {
		t.Fatalf("a retry was written %d times", n)
	}
	// the network came back: the pauses start over
	before := asked()
	a.svc.RetryNow(nil)
	w.tick(a)
	a.svc.Wait()
	w.clock.Add(3 * time.Second)
	w.tick(a)
	a.svc.Wait()
	if n := asked() - before; n != 2 {
		t.Fatalf("%d lookups in the 3 s after the return, want two", n)
	}
}

// Without the jitter turned off, the accounts that wait are not all due at the instant of the return.
func TestAccountsAreSpreadOverTheFirstSecondsAfterAReturn(t *testing.T) {
	w := newWorld(t)
	w.tune = func(sc *ServiceConfig) { sc.NoJitter = false }
	a := w.newPeer()
	w.tune = nil
	for i := range 15 {
		if _, err := a.svc.Send(t.Context(), [32]byte{1, byte(i)}, text("x")); err != nil {
			t.Fatal(err)
		}
	}
	w.tick(a)
	a.svc.Wait()
	w.clock.Add(time.Hour)
	a.svc.RetryNow(nil)
	now := w.clock.Now().UnixNano()
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	later := 0
	for _, it := range a.svc.items {
		if it.Next > now+int64(2*time.Second) {
			t.Fatalf("due %v after the return", time.Duration(it.Next-now))
		}
		if it.Next > now {
			later++
		}
	}
	if later < 10 {
		t.Fatalf("%d of 15 were spread", later)
	}
}

// The letters after the first ones follow one by one, not in a lump at the next look at the outbox: the
// service wakes the dispatcher itself when the next one is due.
func TestTheLettersAfterAReturnGoOneByOne(t *testing.T) {
	w := newWorld(t)
	w.tune = func(sc *ServiceConfig) { sc.NoJitter = true }
	a := w.newPeer()
	w.tune = nil
	b := w.newPeer()
	w.down[b.self.Device], w.mailDown = true, true
	for range 60 {
		w.send(a, b, "queued")
	}
	w.tick(a)
	a.svc.Wait()
	w.clock.Add(time.Hour)
	w.mu.Lock()
	w.down[b.self.Device] = false
	w.mu.Unlock()
	a.svc.RetryNow(nil)
	for step := 0; len(b.texts()) < 60; step++ {
		select {
		case <-a.svc.Woken():
		case <-time.After(time.Second):
			t.Fatalf("nothing woke the dispatcher with %d of 60 gone", len(b.texts()))
		}
		before := len(b.texts())
		w.tick(a)
		a.svc.Wait()
		if n := len(b.texts()) - before; step > 0 && n > 3 {
			t.Fatalf("%d letters went at once", n)
		}
		if step > 200 {
			t.Fatalf("%d of 60 after %d wakes", len(b.texts()), step)
		}
		w.clock.Add(returnGap)
	}
}

// A second report of a return, which the platform may send in a row, puts nothing off.
func TestARepeatedReturnOnlyBringsLettersNearer(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.down[b.self.Device], w.mailDown = true, true
	for range 100 {
		w.send(a, b, "queued")
	}
	w.tick(a)
	a.svc.Wait()
	w.clock.Add(time.Hour)
	next := func() map[[16]byte]int64 {
		a.svc.mu.Lock()
		defer a.svc.mu.Unlock()
		out := map[[16]byte]int64{}
		for id, it := range a.svc.items {
			if it.State == StateWaiting {
				out[id] = it.Next
			}
		}
		return out
	}
	a.svc.RetryNow(nil)
	first := next()
	w.clock.Add(1500 * time.Millisecond)
	a.svc.RetryNow(nil)
	later := 0
	for id, at := range next() {
		if at > first[id] {
			later++
		}
	}
	if len(first) < 100 || later != 0 {
		t.Fatalf("%d of %d were put off by the second report", later, len(first))
	}
}
