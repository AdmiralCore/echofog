package v2api

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

type ringOnly struct {
	CallSender
	ring *app.Ring
}

func (r ringOnly) Ring() *app.Ring { return r.ring }

// The "decline" button reaches the core: the caller is refused and the other devices of the account are told.
func TestDeclineCallRefusesTheCallAtTheCore(t *testing.T) {
	var sent []chatpb.CallKind
	var told []string
	ring := app.NewRing(app.RingConfig{
		Send:     func(_ [32]byte, c *chatpb.CallSignal) error { sent = append(sent, c.GetKind()); return nil },
		Mutual:   func([32]byte) bool { return true },
		Answered: func(id string) { told = append(told, id) },
	})
	t.Cleanup(ring.Close)
	b := NewCallBackend(nil)
	b.SetSender(ringOnly{ring: ring})
	ring.Handle([32]byte{9}, &chatpb.CallSignal{CallId: "call_no", Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: make([]byte, 32)}, time.Now())
	if err := b.DeclineCall("call_no"); err != nil {
		t.Fatal(err)
	}
	if len(sent) == 0 || sent[len(sent)-1] != chatpb.CallKind_CALL_KIND_DECLINE || len(told) != 1 || told[0] != "call_no" {
		t.Fatalf("sent %v, told %v", sent, told)
	}
	// a call that is over, or never was, is nothing to complain about
	if err := b.DeclineCall("call_no"); err != nil {
		t.Fatal(err)
	}
}
