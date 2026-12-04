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

// The desktop subscribes once at start-up, before the app layer is attached: it hears of the delivery of its
// messages all the same, until it stops listening.
func TestV2MessageStatesReachASubscriberOfBeforeTheAttach(t *testing.T) {
	api, _ := newMsgApi(t)
	var got []MessageStateDTO
	api.OnMessageState(func(e MessageStateDTO) { got = append(got, e) })
	f := &fakeMsg{}
	api.AttachV2Messenger(f)
	f.pushState(app.MessageState{ID: "ev1", State: app.StateDelivered})
	require.Equal(t, []MessageStateDTO{{ID: "ev1", State: "delivered"}}, got)
	api.OnMessageState(nil)
	f.pushState(app.MessageState{ID: "ev2", State: app.StateDelivered})
	require.Len(t, got, 1, "nobody listens any more")
}
