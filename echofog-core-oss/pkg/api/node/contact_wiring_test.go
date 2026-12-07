package node

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The chat service of the app knows who is a contact: letters to members ask it before they answer a request for our
// address, and so does an announcement of a queue.
func TestTheChatServiceOfTheAppKnowsTheContacts(t *testing.T) {
	a, b := newV2Pair(t)
	require.False(t, b.rt.Chat().Contact([32]byte(a.rt.Self().NodeID)), "a stranger")
	_, bSeesA := befriend(t, a, b)
	require.True(t, b.rt.Chat().Contact([32]byte(a.rt.Self().NodeID)), "a contact")
	require.NoError(t, b.api.BlockPeer(bSeesA))
	require.False(t, b.rt.Chat().Contact([32]byte(a.rt.Self().NodeID)), "a blocked contact")
}
