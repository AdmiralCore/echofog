package media

import (
	"bytes"
	"testing"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A stream forgotten and then watched again is a live stream: its book is kept once more.
func TestMediaDispatcher_StreamWatchedAgainKeepsItsBook(t *testing.T) {
	bcast, self := pid(1), pid(2)
	key := newKey(t)
	engine := tree.NewStreamTreeEngine()
	engine.ApplyManifest(&tree.StreamManifest{
		StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{self},
		ParentMap:        map[types.PeerID]types.PeerID{self: bcast},
		DistributionTree: map[types.PeerID][]types.PeerID{bcast: {self}},
	})
	d := NewMediaDispatcher(self, &mockSender{}, &mockConsumer{}, engine)
	defer d.Close()
	require.NoError(t, d.SetRoomKey(key))

	send := func(seq uint32) {
		frags, err := SealUnit(&MediaPacket{Kind: FrameVideo, Seq: seq, Broadcaster: bcast, StreamID: "s1", Payload: bytes.Repeat([]byte{byte(seq)}, 200)}, key)
		require.NoError(t, err)
		for _, f := range frags {
			require.NoError(t, d.ProcessIncomingVideo(f, bcast))
		}
	}

	d.SetStreamWatching("s1", true)
	send(1)
	require.Equal(t, uint64(1), d.StreamStats()["s1"].Delivered)

	d.SetStreamWatching("s1", false)
	d.ForgetStream("s1")
	require.NotContains(t, d.StreamStats(), "s1")

	d.SetStreamWatching("s1", true)
	send(2)
	assert.Equal(t, uint64(1), d.StreamStats()["s1"].Delivered, "the stream watched again keeps no book")
}

// A NACK from a child that crossed the end of the stream is answered after ForgetStream while the
// tree still names the child: counting it must not bring the book back.
func TestMediaDispatcher_LateNackDoesNotResurrectBook(t *testing.T) {
	bcast, self, child := pid(1), pid(2), pid(3)
	engine := tree.NewStreamTreeEngine()
	engine.ApplyManifest(&tree.StreamManifest{
		StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{self, child},
		ParentMap:        map[types.PeerID]types.PeerID{self: bcast, child: self},
		DistributionTree: map[types.PeerID][]types.PeerID{bcast: {self}, self: {child}},
	})
	d := NewMediaDispatcher(self, &mockSender{}, nil, engine)
	defer d.Close()

	d.ForgetStream("s1")
	require.NotEmpty(t, d.ServeNack(child, "s1", []NackEntry{{Seq: 7}}),
		"the NACK must reach the counting step, or the test proves nothing")
	assert.NotContains(t, d.StreamStats(), "s1", "a late NACK resurrected the book of a forgotten stream")
}
