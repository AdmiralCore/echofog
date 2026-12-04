package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// What chat/2 hands over is acknowledged only when it was written: a failed write is an error of
// Events.Message, a refusal is not.

// groupLogStore is the store of the log of every node newGroupWorld builds.
var groupLogStore = func(kv store.KV) store.KV { return kv }

// failKV fails the writes of the keys under prefix while broken is set.
type failKV struct {
	store.KV
	prefix string
	broken *bool
}

func (k failKV) Put(key, v []byte) error {
	if *k.broken && strings.HasPrefix(string(key), k.prefix) {
		return errors.New("disk full")
	}
	return k.KV.Put(key, v)
}

func (k failKV) PutTTL(key, v []byte, _ time.Duration) error { return k.Put(key, v) }

func TestAFailedWriteIsAnErrorOfTheChatEventAndARefusalIsNot(t *testing.T) {
	var broken, off bool
	groupLogStore = func(kv store.KV) store.KV { return failKV{kv, "", &broken} }
	groupWorldConfig = func(c *app.Config) { c.Store = failKV{c.Store, "", &off} }
	t.Cleanup(func() {
		groupLogStore = func(kv store.KV) store.KV { return kv }
		groupWorldConfig = nil
	})
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	alice.befriend(t, bob)
	bob.befriend(t, alice)
	ctx := context.Background()
	if _, err := bob.app.ChatSend(ctx, dmRef(alice), app.SendReq{Text: "на диск"}); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	var pm *chatpb.PersonalMessageProto
	for _, l := range w.queue {
		if l.to == alice.node && len(l.pm.GetConvEvent()) > 0 {
			pm = l.pm
		}
	}
	w.queue = nil
	w.mu.Unlock()
	if pm == nil {
		t.Fatal("no letter for alice")
	}
	ev := alice.app.ChatEvents(nil)
	take := func(m *chatpb.PersonalMessageProto) error {
		return ev.Message(chat.Incoming{ID: [16]byte{1}, From: bob.node, Message: m})
	}

	broken = true
	if err := take(pm); !errors.Is(err, convlog.ErrStore) {
		t.Fatalf("a message that was not written: %v", err)
	}
	broken = false
	bad := append([]byte(nil), pm.GetConvEvent()...)
	bad[len(bad)-1] ^= 1
	if err := take(&chatpb.PersonalMessageProto{ConvEvent: bad}); err != nil {
		t.Fatalf("a refused event would come for ever: %v", err)
	}
	if err := take(pm); err != nil {
		t.Fatalf("with room again: %v", err)
	}
	if got := historyLen(t, alice, dmRef(bob)); got != 1 {
		t.Fatalf("alice has %d messages", got)
	}

	// a file offer
	if err := take(&chatpb.PersonalMessageProto{Type: chatpb.PersonalMessageType_MSG_TYPE_FILE, Id: "x"}); err != nil {
		t.Fatalf("a bad offer would come for ever: %v", err)
	}
	offer := offerOf(t, bob.node, 1)
	off = true
	if err := take(offer); !errors.Is(err, convlog.ErrStore) {
		t.Fatalf("an offer that was not written: %v", err)
	}
	off = false
	if err := take(offer); err != nil {
		t.Fatalf("the offer with room again: %v", err)
	}
	if got, err := alice.app.ListFileTransfers(""); err != nil || len(got) != 1 {
		t.Fatalf("%d transfers, %v", len(got), err)
	}
}

// An offer that could not be written down is taken as new when it comes again: it is there after a
// restart.
func TestAnOfferThatWasNotWrittenIsTakenAgain(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	var off bool
	b.appKV = failKV{b.rig.kv, "", &off}
	b.restart()
	offer := offerOf(t, a.node, 1)
	off = true
	if err := b.app.OnFileOffer(a.node, offer); !errors.Is(err, convlog.ErrStore) {
		t.Fatalf("an offer that was not written: %v", err)
	}
	off = false
	if err := b.app.OnFileOffer(a.node, offer); err != nil {
		t.Fatalf("the same offer again: %v", err)
	}
	b.restart()
	if got, err := b.app.ListFileTransfers(""); err != nil || len(got) != 1 {
		t.Fatalf("after the restart %d transfers, %v", len(got), err)
	}
}
