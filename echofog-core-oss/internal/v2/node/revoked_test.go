package node_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// A member that holds the list without the removed device ends its session with it, takes no new one and dials none;
// the device of the same account that stays is served as before.
func TestARemovedDeviceGetsNoSession(t *testing.T) {
	oldIdentity, oldSeq := newIdentity, listSeq
	defer func() { newIdentity, listSeq = oldIdentity, oldSeq }()
	seeds, _ := identity.NewThrowawaySeeds()
	second, _ := identity.NewThrowawaySeeds()
	second.Account = seeds.Account
	device := func(s identity.ThrowawaySeeds, q *carrierQueue, mark string) *testNode {
		newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(s) }
		listSeq = 1
		var ls []carrier.Listener
		if q != nil {
			ls = []carrier.Listener{q}
		}
		return newTestNodeFull(t, cards.Visible, false, ls, nil, nil, func(c *node.Config) {
			if mark != "" {
				if err := c.Store.Store(node.PublishNamespace).Put([]byte(mark), []byte{1}); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	stays := device(seeds, nil, "")
	gone := device(second, nil, node.LinkedKey)
	if _, err := stays.rt.AddLinkedDevice(gone.device.Public()); err != nil {
		t.Fatal(err)
	}
	if err := gone.rt.AddOwnDeviceListForTest(listOf(t, stays).Env.Raw); err != nil {
		t.Fatal(err)
	}
	newIdentity, listSeq = oldIdentity, oldSeq
	in := newCarrierQueue()
	member := newTestNodeFull(t, cards.Visible, false, []carrier.Listener{in}, nil, nil, nil)
	member.start(t)
	stays.start(t)
	gone.start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	dial := func(from *testNode) (*mux.Session, error) {
		pair := memcarrier.NewQUIC()
		in.push(pair.Server)
		_, s, err := from.rt.Session(ctx, member.id.DeviceID, node.DialOpt{Card: member.peerCard(t), Carrier: pair.Client})
		return s, err
	}
	ends := func(s *mux.Session, what string) {
		t.Helper()
		select {
		case <-s.Done():
		case <-time.After(10 * time.Second):
			t.Fatal(what)
		}
	}
	live, err := dial(gone)
	if err != nil {
		t.Fatalf("before the removal: %v", err)
	}
	waitFor(t, 10*time.Second, "the member holds the session", func() bool {
		return member.rt.HasSessionForTest(gone.id.DeviceID)
	})

	if err := stays.rt.RevokeDevice(gone.device.Public()); err != nil {
		t.Fatal(err)
	}
	without := listOf(t, stays).Env.Raw
	if gone.rt.Revoked() {
		t.Fatal("removed before it heard of it")
	}
	if err := member.rt.AddOwnDeviceListForTest(without); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "the member ends the live session with the removed device", func() bool {
		return !member.rt.HasSessionForTest(gone.id.DeviceID)
	})
	select {
	case <-live.Done():
	default:
		_ = live.Close() // the other end may not have heard yet
	}

	if s, err := dial(gone); err == nil {
		ends(s, "the removed device got a new session")
	}
	// the refusal carries the list that removed it, and the device takes it
	waitFor(t, 10*time.Second, "the removed device holds the list that removed it", func() bool {
		return bytes.Equal(gone.rt.HeldListForTest(gone.id.NodeID), without)
	})
	// and applies it to itself: it is removed, and being a copy made by a link it is to be erased
	if !gone.rt.Revoked() || !gone.rt.RevokedCopy() {
		t.Fatalf("the removed device: removed %v, to be erased %v", gone.rt.Revoked(), gone.rt.RevokedCopy())
	}
	if member.rt.HasSessionForTest(gone.id.DeviceID) {
		t.Fatal("the member keeps a session with the removed device")
	}
	if _, _, err := member.rt.Session(ctx, gone.id.DeviceID, node.DialOpt{Card: gone.peerCard(t), Carrier: memcarrier.NewQUIC().Client}); !errors.Is(err, session.ErrDeviceRevoked) {
		t.Fatalf("dialing the removed device: %v", err)
	}
	s, err := dial(stays)
	if err != nil {
		t.Fatalf("the device that stays: %v", err)
	}
	select {
	case <-s.Done():
		t.Fatalf("the device that stays was refused: %v", s.Err())
	case <-time.After(500 * time.Millisecond):
	}
}
