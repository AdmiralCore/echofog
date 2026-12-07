package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// Two relays; both ends are connected to both. The call goes through one; its line dies. The same
// session takes a circuit through the other relay and the media comes back, with no new call.
func TestRelayedCallMovesToTheOtherRelayWhenOneDies(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	relays := []*reachRelay{newReachRelay(t, nil), newReachRelay(t, nil)}
	callee, caller := reachClientWith(t, asBuilt), reachClientWith(t, asBuilt)
	lines := make([]*memcarrier.Pair, 2)
	for i, r := range relays {
		lines[i] = callee.joinPair(t, r)
		caller.join(t, r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	link, _, err := callee.rt.ReachLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	card, secret := openLink(t, link)
	_, sess, err := caller.rt.Session(ctx, callee.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: true})
	if err != nil {
		t.Fatalf("dial through a relay: %v", err)
	}
	from := caller.id.DeviceID
	callee.rt.SetCallAdmit(func(d [32]byte) bool { return d == [32]byte(from) })
	var got int
	var mu chan struct{} = make(chan struct{}, 1)
	mu <- struct{}{}
	callee.rt.CallTransport().RegisterFastFrameHandler(transport.MediaAudio, func([]byte, types.PeerID) error {
		<-mu
		got++
		mu <- struct{}{}
		return nil
	})
	count := func() int { <-mu; defer func() { mu <- struct{}{} }(); return got }
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				_ = caller.rt.CallTransport().SendUnreliableFrame(types.PeerID(callee.id.DeviceID), transport.MediaAudio, make([]byte, 1000))
			}
		}
	}()
	waitFor(t, 10*time.Second, "media through a relay", func() bool { return count() > 20 })

	used := -1
	t.Logf("connects: %d %d", relays[0].rt.RelayConnectsForTest(), relays[1].rt.RelayConnectsForTest())
	for i, r := range relays {
		if r.rt.RelayConnectsForTest() > 0 {
			used = i
		}
	}
	if used < 0 {
		t.Fatal("no relay took the CONNECT")
	}
	_ = lines[used].Server.Close() // the relay is gone for the callee: its circuit dies
	t0 := time.Now()
	before := count()
	waitFor(t, 15*time.Second, "media again through the other relay", func() bool { return count() > before+20 })
	t.Logf("media back after %v", time.Since(t0))
	select {
	case <-sess.Done():
		t.Fatal("the session was thrown away")
	default:
	}
	other := 1 - used
	if relays[other].rt.RelayConnectsForTest() == 0 {
		t.Fatal("the new circuit did not go through the other relay")
	}
}
