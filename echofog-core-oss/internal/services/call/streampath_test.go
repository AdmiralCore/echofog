package call

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// STREAM-METRICS-1a: the path a stream takes, its changes and the first overflow of a queue.

type pathSender struct {
	media.FrameSender
	paths map[types.PeerID]transport.PathInfo
	drops transport.LinkDrops
	burst int
}

func (s *pathSender) PathInfo(p types.PeerID) (transport.PathInfo, bool) {
	i, ok := s.paths[p]
	return i, ok
}

func (s *pathSender) ActivePath(p types.PeerID) (uint64, string, bool) {
	i, ok := s.paths[p]
	return i.ID, i.Kind, ok
}

func (s *pathSender) LinkDrops() transport.LinkDrops { return s.drops }

func (s *pathSender) TakeBurstPeak() int {
	n := s.burst
	s.burst = 0
	return n
}

func (s *pathSender) PortQueue() (int, int) { return 3, 900 }

func pathRig(t *testing.T) (*rateRig, *pathSender) {
	rg, _ := loggedRig(t)
	s := &pathSender{FrameSender: rg.cm.sender, paths: map[types.PeerID]transport.PathInfo{
		rg.viewer: {ID: 2, Kind: "relay", RTT: 90 * time.Millisecond, MinRTT: 60 * time.Millisecond,
			HasCarrier: true, CwndBytes: 125000, CarrierRTT: 50 * time.Millisecond, Queue: 4, QueuePeak: 80},
	}}
	rg.cm.sender = s
	return rg, s
}

func TestStreamDiagTellsThePathToTheViewer(t *testing.T) {
	rg, s := pathRig(t)
	rg.clean(11000) // the viewer's report names it as who the stream goes to
	s.burst = 42
	link := rg.cm.linkDiagLocked(rg.room, "s")
	require.NotNil(t, link)
	assert.Equal(t, "relay", link.Path.Kind)
	assert.Equal(t, uint64(2), link.Path.ID)
	assert.Equal(t, 20000, link.CwndKbps, "125000 bytes per 50 ms")
	assert.Equal(t, 42, link.MaxBurst)
	assert.Equal(t, 3, link.PortQueue)
	assert.Equal(t, 900, link.PortQueueMax)
	assert.Nil(t, rg.cm.linkDiagLocked(rg.room, "nobody's"))
}

func TestStreamDiagTellsThePathToTheParentOfAWatchedStream(t *testing.T) {
	rg, _ := pathRig(t)
	room := rg.room
	room.watching["w"] = true
	require.True(t, room.StreamEngine.ApplyManifest(&tree.StreamManifest{StreamID: "w", Broadcaster: rg.viewer, Epoch: 1,
		Subscribers: []types.PeerID{rg.cm.selfID}, ParentMap: map[types.PeerID]types.PeerID{rg.cm.selfID: rg.viewer},
		DistributionTree: map[types.PeerID][]types.PeerID{rg.viewer: {rg.cm.selfID}}}))
	link := rg.cm.linkDiagLocked(room, "w")
	require.NotNil(t, link)
	assert.Equal(t, uint64(2), link.Path.ID)
}

func TestStreamEventsTellAPathChangeOnce(t *testing.T) {
	rg, s := pathRig(t)
	out := logsOf(rg)
	rg.room.ConnectedPeers[rg.viewer] = tree.PeerNodeProfile{PeerID: rg.viewer}
	rg.cm.pathEventsLocked(rg.room, rg.now)
	rg.cm.pathEventsLocked(rg.room, rg.now.Add(time.Second))
	require.Len(t, streamEvents(out, "path"), 1, out.String())
	assert.Contains(t, streamEvents(out, "path")[0], "path=relay path_id=2")

	i := s.paths[rg.viewer]
	i.ID, i.Kind = 3, "direct"
	s.paths[rg.viewer] = i
	rg.cm.pathEventsLocked(rg.room, rg.now.Add(2*time.Second))
	require.Len(t, streamEvents(out, "path"), 2, out.String())
	assert.Contains(t, streamEvents(out, "path")[1], "path=direct path_id=3")

	delete(s.paths, rg.viewer)
	rg.cm.pathEventsLocked(rg.room, rg.now.Add(3*time.Second))
	rg.cm.pathEventsLocked(rg.room, rg.now.Add(4*time.Second))
	require.Len(t, streamEvents(out, "path"), 3, out.String())
	assert.Contains(t, streamEvents(out, "path")[2], "path=none")
}

func TestStreamEventsTellAnOverflowAtMostOnceASecond(t *testing.T) {
	rg, s := pathRig(t)
	out := logsOf(rg)
	at := rg.now
	rg.cm.overflowEventLocked(rg.room, at)
	assert.Empty(t, streamEvents(out, "overflow"))
	s.drops.Port = 5
	rg.cm.overflowEventLocked(rg.room, at.Add(100*time.Millisecond))
	require.Len(t, streamEvents(out, "overflow"), 1, out.String())
	assert.Contains(t, streamEvents(out, "overflow")[0], "port=5")
	s.drops.Port, s.drops.Carrier = 9, 2
	rg.cm.overflowEventLocked(rg.room, at.Add(500*time.Millisecond))
	require.Len(t, streamEvents(out, "overflow"), 1, "within the second")
	rg.cm.overflowEventLocked(rg.room, at.Add(1200*time.Millisecond))
	require.Len(t, streamEvents(out, "overflow"), 2, out.String())
	assert.Contains(t, streamEvents(out, "overflow")[1], "port=4 session=0 carrier=2")
}

// A watched stream tells what this node last reported to its parent: what the regulator at the
// other end reacted to.
func TestStreamDiagTellsTheReportSentUp(t *testing.T) {
	rg, _ := pathRig(t)
	rg.room.sentFeedback["w"] = media.Feedback{Level: media.PathHeavy, Kbps: 700, Loss: 0.11, DelayMs: 120}
	fb := rg.cm.sentFeedbackLocked(rg.room, "w")
	require.NotNil(t, fb)
	assert.Equal(t, 700, fb.Kbps)
	assert.Nil(t, rg.cm.sentFeedbackLocked(rg.room, "s"))
}
