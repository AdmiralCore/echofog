package chat

import (
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// killedKV loses every write from the moment gone says so, as a killed process would.
type killedKV struct {
	store.KV
	gone func() bool
}

func (k killedKV) Put(key, v []byte) error {
	if k.gone() {
		return errors.New("the process is gone")
	}
	return k.KV.Put(key, v)
}

func (k killedKV) PutTTL(key, v []byte, ttl time.Duration) error {
	if k.gone() {
		return errors.New("the process is gone")
	}
	return k.KV.PutTTL(key, v, ttl)
}

func (k killedKV) Delete(key []byte) error {
	if k.gone() {
		return errors.New("the process is gone")
	}
	return k.KV.Delete(key)
}

// The sender is killed after its letter got through and before the delivery was written down: after the restart the
// letter goes again, the receiver shows it once and the state ends as delivered.
func TestKilledBeforeTheDeliveryWasWritten(t *testing.T) {
	w := newWorld(t)
	var a, b *peer
	killed := false
	w.tune = func(sc *ServiceConfig) {
		sc.Store = killedKV{sc.Store, func() bool { return killed && a != nil && sc.Self.Device == a.self.Device }}
	}
	a, b = w.newPeer(), w.newPeer()
	// from the moment b holds the text, a writes nothing
	id := w.send(a, b, "once")
	killed = true
	w.tick(a)
	if got := b.texts(); len(got) != 1 {
		t.Fatalf("b got %v", got)
	}
	killed = false
	a.restart()
	if st, ok := a.svc.Status(id); !ok || st == StateDelivered {
		t.Fatalf("after the restart: %v %v (the delivery must not have been written)", st, ok)
	}
	w.clock.Add(time.Minute)
	w.tick(a)
	if got := b.texts(); len(got) != 1 {
		t.Fatalf("shown %d times", len(got))
	}
	if st, _ := a.svc.Status(id); st != StateDelivered {
		t.Fatalf("status %v", st)
	}
}
