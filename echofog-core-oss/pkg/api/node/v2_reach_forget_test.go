package node

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// v2HasSession says whether p holds a live session with the other stack.
func v2HasSession(p, other *v2Peer) bool {
	device := v2DeviceOf(other)
	for _, s := range v2RuntimeOf(p).Status().Sessions {
		// the table keeps a closed session until its sweep, and one whose other end closed it stays
		// without a path for the grace of a repair
		if s.Device == device && !s.GoingAway && len(s.Paths) > 0 {
			return true
		}
	}
	return false
}

// A blocked or deleted contact loses the way in: the sessions end, the passes of both directions go,
// and they do not come back by what is still up or by the next message (review H1). The side that
// opened the link blocks here, so the session in question is one it opened itself.
func TestV2ReachBlockedContactLosesTheWay(t *testing.T) {
	entry := newV2Entry(t)
	a, b := newV2Client(t, "block-a"), newV2Client(t, "block-b")
	a.start()
	b.start()
	joinEntry(t, a, entry)
	joinEntry(t, b, entry)
	v2ReachContacts(t, a, b)
	require.True(t, v2HasSession(b, a), "b holds the session it opened by the link")

	require.NoError(t, b.api.BlockPeer(a.wantNode()))

	eventually(t, "the sessions with the blocked contact end", func() bool {
		return !v2HasSession(b, a) && !v2HasSession(a, b)
	})
	// the other side still holds what it was given and tries again; nothing comes back
	_, _ = a.api.ChatSend(ChatRef{Kind: "dm", ID: b.wantNode()}, SendRequest{Text: "после блокировки"})
	require.Never(t, func() bool {
		return v2HasSession(b, a) || v2HasMessage(b, ChatRef{Kind: "dm", ID: a.wantNode()}, "после блокировки")
	}, 8*time.Second, 200*time.Millisecond, "a blocked contact does not get back in")
}
