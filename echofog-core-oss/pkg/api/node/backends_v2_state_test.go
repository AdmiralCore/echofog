package node

import (
	"encoding/hex"
	"sync"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// The window moves the ticks of a message by "message:state": at protocol 2 the event comes too, to a
// subscription made before the app layer was attached (the desktop subscribes once, when it starts).
func TestV2MessageStateReachesTheWindow(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	var mu sync.Mutex
	var first, second []MessageStateDTO
	api.OnMessageState(func(s MessageStateDTO) { mu.Lock(); first = append(first, s); mu.Unlock() })
	f := &fakeMsg{}
	api.AttachV2Messenger(f)
	var peer [32]byte
	peer[0] = 0xab
	f.pushState(app.MessageState{Peer: peer, ID: "m1", State: app.StateRead})
	mu.Lock()
	require.Equal(t, []MessageStateDTO{{PeerID: hex.EncodeToString(peer[:]), ID: "m1", State: "read"}}, first)
	mu.Unlock()

	// a later subscription replaces the earlier one
	api.OnMessageState(func(s MessageStateDTO) { mu.Lock(); second = append(second, s); mu.Unlock() })
	f.pushState(app.MessageState{ID: "m2", State: app.StateDelivered})
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, first, 1)
	require.Equal(t, []MessageStateDTO{{ID: "m2", State: "delivered"}}, second, "no account known: no peer")
}

// stateFake adds the delivery states to the fake app layer.
type stateFake struct {
	*fakeMsg
	watch func(event, state string)
}

func (f *stateFake) WatchMessageState(fn func(event, state string)) (cancel func()) {
	f.watch = fn
	return func() { f.watch = nil }
}

// The desktop subscribes once at start-up, before the app layer is attached: it hears of the delivery of its
// messages all the same.
func TestV2MessageStatesReachASubscriberOfBeforeTheAttach(t *testing.T) {
	api, f := newMsgApi(t)
	s := &stateFake{fakeMsg: f}
	var got []MessageStateDTO
	api.OnMessageState(func(e MessageStateDTO) { got = append(got, e) })
	api.AttachV2Messenger(s)
	require.NotNil(t, s.watch, "nobody listens to the delivery states")
	s.watch("ev1", "delivered")
	require.Equal(t, []MessageStateDTO{{ID: "ev1", State: "delivered"}}, got)
	api.OnMessageState(nil)
	require.Nil(t, s.watch)
}
