package chat

import (
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The three things a device queues for its own account have room of their own: records of contacts do not take the
// places of copies of letters, copies of what came in leave half of them to what this device wrote, and a full queue of
// copies does not shut the records out.
func TestRecordsAndCopiesForOwnDevicesDoNotCrowdEachOtherOut(t *testing.T) {
	w := newWorld(t)
	a := w.newPeer()
	a2 := w.newSibling(a)
	a.svc.cfg.MaxOutboxPerPeer = 8
	w.mu.Lock()
	w.down[a2.self.Device] = true
	w.mu.Unlock()
	record := func() bool {
		return a.svc.SendOwnWire(a2.self.Device, &chatpb.PersonalMessageProto{Metadata: ContactWirePrefix + "{}"}, time.Hour) == nil
	}
	count := func(try func() bool) (n int) {
		for range 20 {
			if try() {
				n++
			}
		}
		return n
	}
	if n := count(record); n != 2 {
		t.Fatalf("%d records queued, want a quarter of the room: 2", n)
	}
	if n := count(func() bool { return a.svc.SendOwnLow(ownCopy("came in"), time.Hour) == 1 }); n != 4 {
		t.Fatalf("%d copies of what came in queued, want half: 4", n)
	}
	if n := count(func() bool { return a.svc.SendOwn(ownCopy("mine"), time.Hour) == 1 }); n != 4 {
		t.Fatalf("%d copies of what was written queued beside the others, want 4", n)
	}
	b := w.newPeer()
	c := w.newPeer()
	c2 := w.newSibling(c)
	_, _ = b, c2
	c.svc.cfg.MaxOutboxPerPeer = 8
	w.mu.Lock()
	w.down[c2.self.Device] = true
	w.mu.Unlock()
	if n := count(func() bool { return c.svc.SendOwn(ownCopy("full"), time.Hour) == 1 }); n != 8 {
		t.Fatalf("%d copies queued, want 8", n)
	}
	if err := c.svc.SendOwnWire(c2.self.Device, &chatpb.PersonalMessageProto{Metadata: ContactWirePrefix + "{}"}, time.Hour); err != nil {
		t.Fatalf("a record beside a full queue of copies: %v", err)
	}
	if got, want := a.svc.Recount().PerPeer[a.self.Node], a.svc.Stats().PerPeer[a.self.Node]; got != want {
		t.Fatalf("counted again %d, kept %d", got, want)
	}
}

// accountKeys answers for an account with the keys of its first device, as a directory does that holds one answer per
// account; what it keeps of the others it gives when one of them is named.
type accountKeys struct{ *dirFake }

func (d accountKeys) Resolve(ctx context.Context, node [32]byte) (*dht.Resolved, error) {
	res, err := d.dirFake.Resolve(ctx, node)
	if err != nil {
		return nil, err
	}
	res.Prekeys = res.Prekeys[:1]
	return res, nil
}

func (d accountKeys) Known(ctx context.Context, node [32]byte) (*dht.Resolved, error) {
	res, err := d.dirFake.Resolve(ctx, node)
	dev, ok := deviceOf(ctx)
	if err != nil || !ok {
		return nil, errNoData
	}
	var mine []*objects.Prekeys
	for _, p := range res.Prekeys {
		if p.DeviceID == dev {
			mine = append(mine, p)
		}
	}
	res.Prekeys = mine
	return res, nil
}

// The first letter of a second device of a contact opens though the answer for the account carries the keys of
// another one.
func TestTheFirstLetterOfAnotherDeviceOfAnAccountOpens(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	b2 := w.newSibling(b)
	a.svc.cfg.Dir = accountKeys{(*dirFake)(w)}
	if _, err := b2.svc.Send(context.Background(), a.self.Node, text("from the second one")); err != nil {
		t.Fatal(err)
	}
	w.tick(b2)
	w.drain(a)
	if got := a.texts(); len(got) != 1 || got[0] != "from the second one" {
		t.Fatalf("got %v", got)
	}
}
