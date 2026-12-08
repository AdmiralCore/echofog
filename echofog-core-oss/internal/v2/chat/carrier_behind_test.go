package chat

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/dht"
)

// What is written after the letter that starts a session does not get there before it.

// cardOf holds the card of the one other device, with no queues.
type cardOf struct {
	noCards
	res *dht.Resolved
}

func (c cardOf) Peer([32]byte) (*dht.Resolved, []MailTarget, bool) { return c.res, nil, true }

func TestACopyForAnOwnDeviceDoesNotOvertakeTheFirstOne(t *testing.T) {
	w := newWorld(t)
	a := w.newPeer()
	a2 := w.newSibling(a)
	res, err := a.svc.cfg.Dir.Resolve(WithDevice(context.Background(), a2.self.Device), a.self.Node)
	if err != nil {
		t.Fatal(err)
	}
	a.svc.cfg.OwnPeers = cardOf{res: res}
	w.down[a2.self.Device] = true
	a.svc.SendOwn(ownCopy("first"), time.Hour)
	w.tick(a)
	delete(w.down, a2.self.Device)
	a.svc.SendOwn(ownCopy("second"), time.Hour)
	w.tick(a) // the first is not due yet
	a.svc.Wait()
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	// a try that the device refused, having no session for it yet, counts too
	for _, it := range a.svc.items {
		if !it.Init && it.Attempts != 0 {
			t.Error("the second copy was sent ahead of the first")
		}
	}
	if len(a.svc.items) != 2 {
		t.Fatalf("%d copies wait", len(a.svc.items))
	}
}

func TestALetterBehindOneThatIsNowhereIsDueWithIt(t *testing.T) {
	w, a, b, _ := racing(t)
	w.mailDown, w.down[b.self.Device] = true, true
	first := w.send(a, b, "first")
	w.pass(a, 5*time.Second)
	for range 3 { // its pauses grow
		w.clock.Add(10 * time.Minute)
		w.pass(a, 5*time.Second)
		a.svc.Wait()
	}
	second := w.send(a, b, "second")
	w.pass(a, 5*time.Second)
	a.svc.Wait()
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	one, two := a.svc.items[first], a.svc.items[second]
	if rest := time.Unix(0, one.Next).Sub(a.svc.cfg.Now()); rest <= 2*time.Second {
		t.Fatalf("the first is due in %s: the test tells nothing", rest)
	}
	if two.Next != one.Next {
		t.Errorf("the second is due %s after the first", time.Duration(two.Next-one.Next))
	}
}
