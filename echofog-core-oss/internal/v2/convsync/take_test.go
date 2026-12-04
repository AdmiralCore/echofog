package convsync

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// A message the log could not write stays unacknowledged and comes after a restart; one the log
// refuses by its rules is done with.

// brokenKV fails every write while broken is set.
type brokenKV struct {
	store.KV
	broken *bool
}

var errBroken = errors.New("disk full")

func (k brokenKV) Put(key, v []byte) error {
	if *k.broken {
		return errBroken
	}
	return k.KV.Put(key, v)
}

func (k brokenKV) PutTTL(key, v []byte, ttl time.Duration) error {
	if *k.broken {
		return errBroken
	}
	return k.KV.PutTTL(key, v, ttl)
}

func (k brokenKV) Delete(key []byte) error {
	if *k.broken {
		return errBroken
	}
	return k.KV.Delete(key)
}

// laterNet sends through the chat service the peer has now.
type laterNet struct{ p *chatPeer }

func (n laterNet) Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error {
	return ChatNet{n.p.svc}.Send(ctx, to, m)
}

func TestAMessageTheLogCouldNotWriteComesAfterARestart(t *testing.T) {
	_, ps := newChatWorld(t, 2)
	a, b := ps[0], ps[1]
	dm := a.eng.DM(b.pub)
	raw, id, err := a.eng.Log().AppendMessage(dm, "write me", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	b.broken = true
	if err := a.eng.Publish(context.Background(), dm, raw); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := a.svc.Stats().Outbox; n != 1 {
		t.Fatalf("a's outbox %d: delivered although b could not write it", n)
	}
	if _, ok := b.eng.Log().Message(b.eng.DM(a.pub), id); ok {
		t.Fatal("written on a broken disk")
	}
	b.broken = false
	b.restart()
	if err := b.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if m, ok := b.eng.Log().Message(b.eng.DM(a.pub), id); !ok || m.Text != "write me" {
		t.Fatalf("after the restart b has %+v %v", m, ok)
	}
}

func TestTakeTellsAFailedWriteFromARefusal(t *testing.T) {
	_, ps := newChatWorld(t, 2)
	a, b := ps[0], ps[1]
	dm := a.eng.DM(b.pub)
	raw, _, err := a.eng.Log().AppendMessage(dm, "two ways", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	from := a.tw.Account.NodeID()
	take := func(ev []byte) error {
		taken, err := b.eng.Take(context.Background(), from, &chatpb.PersonalMessageProto{ConvEvent: ev})
		if !taken {
			t.Fatal("a log event was not taken for one")
		}
		return err
	}
	bad := append([]byte(nil), raw...)
	bad[len(bad)-1] ^= 1
	b.broken = true
	if err := take(bad); err != nil {
		t.Fatalf("a bad event on a broken disk would come for ever: %v", err)
	}
	if err := take(raw); !errors.Is(err, convlog.ErrStore) {
		t.Fatalf("a failed write: %v", err)
	}
	b.broken = false
	if err := take(raw); err != nil {
		t.Fatalf("with room again: %v", err)
	}
	if msgs, _, _ := b.eng.Log().History(b.eng.DM(a.pub), "", 10); len(msgs) != 1 {
		t.Fatalf("b has %d messages", len(msgs))
	}
}
