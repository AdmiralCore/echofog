package node

// 1158: after a change of the network, what waits for the peer of a session that moved goes at once,
// and what waits for a relay keeps the pause drawn after a return. The clock of the outbox stands
// still, so the pause cannot happen to be short: the outcome is the same in every run.

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// tried notes whom the outbox tries to reach: the directory is asked first, and answers nothing.
type tried struct {
	mu   sync.Mutex
	list [][32]byte
}

func (d *tried) Resolve(_ context.Context, node [32]byte) (*dht.Resolved, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.list = append(d.list, node)
	return nil, errors.New("not found")
}

func (d *tried) take() [][32]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.list
	d.list = nil
	slices.SortFunc(out, func(a, b [32]byte) int { return int(a[0]) - int(b[0]) })
	return slices.Compact(out)
}

type deadLink struct{}

func (deadLink) Deliver(context.Context, [32]byte, []byte) (uint32, error) {
	return 0, errors.New("no way")
}

func TestOnlyWhatWaitsForAMovedPeerGoesAtOnce(t *testing.T) {
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: tw.Account.StorageKey()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ids, err := store.NewIDs(tw.Account.StorageKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ids.Close)
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { return now }
	cr, err := chatcrypto.New(chatcrypto.Config{Device: tw.Device, Store: st.Store, IDs: ids, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cr.Close)
	dir := &tried{}
	svc, err := chat.NewService(chat.ServiceConfig{
		Self:   chat.Self{Node: tw.Account.NodeID(), Device: tw.Device.ID(), Account: tw.Account.Public(), DeviceKey: tw.Device.Public()},
		Crypto: cr, Dir: dir, Link: deadLink{}, Store: st.Store("v2/chat/outbox"), Now: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	pass := func() [][32]byte {
		t.Helper()
		if err := svc.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		svc.Wait()
		return dir.take()
	}

	peer, relay, other := [32]byte{1}, [32]byte{2}, [32]byte{3}
	for _, to := range [][32]byte{peer, relay, other} {
		if _, err := svc.Send(ctx, to, &chatpb.PersonalMessageProto{Text: "waits", Timestamp: now.Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	if got := pass(); !slices.Equal(got, [][32]byte{peer, relay, other}) {
		t.Fatalf("at first %x were tried", got)
	}

	moved := func(node [32]byte, flags uint32) *session.Established {
		return &session.Established{Peer: &handshake.CardInfo{NodeID: node, Flags: flags}}
	}
	r := &Runtime{chat: svc}
	r.afterNetworkChange(false, []*session.Established{moved(peer, 0), moved(relay, objects.FlagRelay)})
	if got := pass(); !slices.Equal(got, [][32]byte{peer}) {
		t.Fatalf("right after the change %x were tried, want the moved peer alone", got)
	}
}
