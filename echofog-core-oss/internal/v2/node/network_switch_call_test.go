package node_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// NET-SWITCH-CALL: call media rides the datagrams of the session with the peer, not a link of its
// own, so a change of the phone's network moves it with the session (path migration). The address
// changes in the middle of a call: the session and its ID stay (no new ringing, no new call), and
// media flows again within callAfterSwitch of the change.
const callAfterSwitch = 2 * time.Second

func TestCallMediaFlowsAgainAfterTheAddressChanged(t *testing.T) {
	t.Parallel()
	queue := newCarrierQueue()
	b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{queue}, nil, pathFeatures)
	a := newTestNodeWith(t, cards.Hidden, false, nil, nil, pathFeatures)
	b.start(t)
	a.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	first := memcarrier.NewQUIC()
	queue.push(first.Server)
	_, sess, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: b.peerCard(t), Carrier: first.Client})
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	sid := sess.SID()
	waitPaths(t, b.rt, a.id.DeviceID, []uint64{0})

	ta, tb := a.rt.CallTransport(), b.rt.CallTransport()
	if ta == nil || tb == nil {
		t.Fatal("call/2 has no transport on the runtime")
	}
	b.rt.SetCallAdmit(func(d [32]byte) bool { return d == [32]byte(a.id.DeviceID) })
	var got atomic.Int64
	tb.RegisterFastFrameHandler(transport.MediaAudio, func([]byte, types.PeerID) error { got.Add(1); return nil })
	send := func() {
		_ = ta.SendUnreliableFrame(types.PeerID(b.id.DeviceID), transport.MediaAudio, []byte("unit"))
	}
	for i := 0; i < 10; i++ {
		send()
		time.Sleep(5 * time.Millisecond)
	}
	waitUntil(t, 3*time.Second, "media before the change", func() bool { return got.Load() >= 10 })

	second := memcarrier.NewQUIC()
	queue.push(second.Server)
	changed := time.Now()
	if err := a.rt.NetworkChanged(ctx, node.DialOpt{Carrier: second.Client}); err != nil {
		t.Fatalf("NetworkChanged: %v", err)
	}
	waitPaths(t, a.rt, b.id.DeviceID, []uint64{2}) // the old address is left
	waitPaths(t, b.rt, a.id.DeviceID, []uint64{2})
	before := got.Load()
	// media is sent at the pace of a call (20 ms) until it comes through on the new path
	for end := changed.Add(callAfterSwitch); got.Load() == before; time.Sleep(20 * time.Millisecond) {
		send()
		if time.Now().After(end) {
			t.Fatalf("no media %v after the change of the address", callAfterSwitch)
		}
	}
	if sess.SID() != sid {
		t.Fatal("the session ID changed: the call would ring again")
	}
	if err := sess.Err(); err != nil {
		t.Fatalf("the session ended on the change: %v", err)
	}
}
