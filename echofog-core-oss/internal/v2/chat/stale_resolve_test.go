package chat

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// lateDir is a directory that does not know the prekeys of the device of one account yet: the account
// was restored on a new device, and what the directory learns of it comes later.
type lateDir struct {
	inner *dirFake
	of    [32]byte
	late  *atomic.Bool
}

func (d *lateDir) Resolve(ctx context.Context, node [32]byte) (*dht.Resolved, error) {
	res, err := d.inner.Resolve(ctx, node)
	if err == nil && node == d.of && d.late.Load() {
		return &dht.Resolved{Devices: res.Devices, Prekeys: []*objects.Prekeys{}}, nil
	}
	return res, err
}

// A device that writes at once, before the recipient has learned of it, is refused. That answer is
// not kept for the cache's minute: the letter goes again when the recipient knows the device, and is
// taken then.
func TestAnInitRefusedForAnUnknownDeviceIsTakenWhenTheDeviceIsKnown(t *testing.T) {
	w := newWorld(t)
	a := w.newPeer()
	var late atomic.Bool
	w.tune = func(sc *ServiceConfig) { sc.Dir = &lateDir{inner: (*dirFake)(w), of: a.self.Node, late: &late} }
	b := w.newPeer()
	w.tune = nil

	late.Store(true)
	w.send(a, b, "first")
	w.tick(a)
	if got := b.texts(); len(got) != 0 {
		t.Fatalf("the recipient took %v from a device it does not know", got)
	}
	late.Store(false)
	w.clock.Add(30 * time.Second) // inside the minute the answer is kept
	w.tick(a)
	if got := b.texts(); len(got) != 1 || got[0] != "first" {
		t.Fatalf("after the device was learned the recipient has %v, want the letter", got)
	}
}
