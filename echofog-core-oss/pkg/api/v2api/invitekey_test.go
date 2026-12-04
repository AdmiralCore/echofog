package v2api

import (
	"context"
	"encoding/hex"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// selfOnly is a call layer of which an invitation needs this node's own ID alone.
type selfOnly struct{ Calls }

func (selfOnly) Self() types.PeerID { return types.PeerID{} }

type ringOf struct{ a *app.App }

func (r ringOf) Ring() *app.Ring { return r.a.Ring() }

// An invitation goes to the contact whether it is named by its node ID or by its account key; a name
// that is neither is refused, not rung into the void.
func TestAnInvitationByKeyOrByNodeReachesTheContactAndAnUnknownNameIsRefused(t *testing.T) {
	h := newHost(t, nil)
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Runtime.Start(ctx); err != nil { // the chat takes letters while the node runs
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = c.Runtime.Stop(context.Background()) })
	key := [32]byte{0x42}
	node := convsync.NodeOf(key)
	blocked := [32]byte{0x43}
	for id, rec := range map[[32]byte]string{node: `{"a":"friend","t":1}`, blocked: `{"a":"barred","t":1,"b":true}`} {
		if err := h.cfg.App.Store.Put([]byte("c/"+hex.EncodeToString(id[:])), []byte(rec)); err != nil {
			t.Fatal(err)
		}
	}
	b := NewCallBackend(selfOnly{})
	b.SetSender(ringOf{c.App})
	var got []app.CallEvent
	c.App.Ring().Subscribe(func(e app.CallEvent) { got = append(got, e) })
	for what, arg := range map[string][32]byte{"node ID": node, "account key": key} {
		got = nil
		inv, err := b.InviteToCall(hex.EncodeToString(arg[:]))
		if err != nil {
			t.Fatalf("by %s: %v", what, err)
		}
		// only the one that was invited can say that it rings
		c.App.OnCallSignal(node, &chatpb.CallSignal{CallId: inv.CallID, Kind: chatpb.CallKind_CALL_KIND_RINGING}, time.Now())
		if !slices.ContainsFunc(got, func(e app.CallEvent) bool { return e.State == app.CallRinging && e.Peer == node }) {
			t.Fatalf("by %s the contact was not invited: %+v", what, got)
		}
	}
	for what, c := range map[string]struct {
		arg  [32]byte
		want error
	}{"a name nobody has": {[32]byte{0x99}, app.ErrNoContact}, "a blocked one": {blocked, app.ErrBlocked}} {
		if inv, err := b.InviteToCall(hex.EncodeToString(c.arg[:])); err == nil || err.Error() != Err(c.want).Error() { // the screen gets the words, not the error
			t.Errorf("%s: %+v, %v", what, inv, err)
		}
	}
}
