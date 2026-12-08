package node

import (
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/stretchr/testify/require"
)

// screenFrame is one synthetic capture unit: a valid RTP header and a body of the given size, the
// way the app's own screen capture hands packets to the call (no display is needed in a test).
var streamSeq atomic.Int64

// nextStreamSeq numbers the synthetic units of a test: a repeated sequence number is a duplicate
// the call layer rightly drops, so every published unit gets a new one.
func nextStreamSeq() int { return int(streamSeq.Add(1)) }

func screenFrame(seq int, size int) []byte {
	p := make([]byte, size)
	p[0], p[1] = 0x80, 0x60 // version 2, marker, payload type 96
	p[2], p[3] = byte(seq>>8), byte(seq)
	p[8], p[9], p[10], p[11] = 0x00, 0x00, 0x00, 0x01
	p[12] = byte(seq)
	p[size-1] = byte(seq * 7)
	return p
}

// videoSink collects the video units a viewer's media layer delivers for one stream.
type videoSink struct {
	mu      sync.Mutex
	payload [][]byte
}

func (s *videoSink) attach(t *testing.T, p *v2Peer) {
	t.Helper()
	p.api.v2l.Lock()
	cm := p.api.v2s.calls.Manager()
	p.api.v2l.Unlock()
	cm.OnMedia = func(pkt *media.MediaPacket) {
		if pkt.Kind != media.FrameVideo {
			return
		}
		s.mu.Lock()
		if len(s.payload) < 8192 {
			s.payload = append(s.payload, append([]byte(nil), pkt.Payload...))
		}
		s.mu.Unlock()
	}
}

func (s *videoSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.payload)
}

func (s *videoSink) units() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.payload...)
}

// capture is the broadcaster's own capture: the rate control and keyframe requests reach it as they
// reach the app's native screen encoder.
type capture struct {
	mu       sync.Mutex
	bitrates []uint64
	keys     int
}

func (c *capture) SetBitrate(bps uint64) {
	c.mu.Lock()
	c.bitrates = append(c.bitrates, bps)
	c.mu.Unlock()
}
func (c *capture) RequestKeyframe() { c.mu.Lock(); c.keys++; c.mu.Unlock() }

func (c *capture) requests() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.keys + len(c.bitrates)
}

// announce is what a viewer's interface hears about a stream: the rich form the call stage uses.
type announce struct {
	mu   sync.Mutex
	info []dto.StreamInfoDTO
	gone []string
}

func (a *announce) attach(t *testing.T, p *v2Peer) {
	t.Helper()
	p.api.SetupStreamInfoCallback(func(info dto.StreamInfoDTO) {
		a.mu.Lock()
		a.info = append(a.info, info)
		a.mu.Unlock()
	})
	p.api.SetupCallCallbacks(nil, nil, func(streamID string) {
		a.mu.Lock()
		a.gone = append(a.gone, streamID)
		a.mu.Unlock()
	}, nil)
}

func (a *announce) latest(streamID string) (dto.StreamInfoDTO, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.info) - 1; i >= 0; i-- {
		if a.info[i].StreamID == streamID {
			return a.info[i], true
		}
	}
	return dto.StreamInfoDTO{}, false
}

func (a *announce) closed(streamID string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, id := range a.gone {
		if id == streamID {
			return true
		}
	}
	return false
}

// publish shares the broadcaster's screen the way the desktop does, at the capture budget: one
// packet of the budget travels to the first relay as one datagram.
func publish(t *testing.T, p *v2Peer, streamID string, n int) {
	t.Helper()
	budget := p.api.CaptureRTPBudget(streamID)
	require.Positive(t, budget)
	require.LessOrEqual(t, budget, 1232, "a capture unit of the budget fits one v2 datagram")
	for i := 0; i < n; i++ {
		p.api.PublishCaptureRTP("screen", screenFrame(nextStreamSeq(), budget))
		time.Sleep(5 * time.Millisecond)
	}
}

// watch waits until the viewer is attached to the stream's tree (units published before that reach
// nobody, which is correct for best-effort video) and then until frames arrive.
func watch(t *testing.T, broadcaster, viewer *v2Peer, streamID string) *videoSink {
	t.Helper()
	sink := &videoSink{}
	sink.attach(t, viewer)
	require.NoError(t, viewer.api.WatchStream(streamID))
	require.Eventually(t, func() bool {
		publish(t, broadcaster, streamID, 6)
		return sink.count() > 0
	}, 20*time.Second, 50*time.Millisecond, "the viewer got no unit of %s", streamID)
	return sink
}

// Two desktops in one process, one shares its screen at 4K60 and the other watches: the viewer is
// told the stream's quality, gets whole capture units that fit one datagram, sees the live stats
// grow with the flow, gets the quality change on the fly, and sees the stream end and start again
// cleanly. No Docker, no display: the frames are synthetic and go through the same path the app's
// own capture uses (CALLS-DESKTOP-1 step 1, part 3).
func TestV2ScreenShareReachesTheViewer(t *testing.T) {
	a, b := newV2Pair(t)
	befriend(t, a, b)
	secret := call.NewInviteSecret()
	_, err := a.api.JoinCall(secret, "")
	require.NoError(t, err)
	_, err = b.api.JoinCall(secret, peerIDOf(t, a).String())
	require.NoError(t, err)
	eventually(t, "each side sees the other", func() bool {
		return rosterHas(a.api.GetCallRoster(), peerIDOf(t, b).String()) &&
			rosterHas(b.api.GetCallRoster(), peerIDOf(t, a).String())
	})

	ann := &announce{}
	ann.attach(t, b)
	enc := &capture{}
	require.NoError(t, a.api.SetCaptureEncoder("screen", enc))

	// the quality presets are live and 4K60 is one of them
	var fourK *dto.StreamQualityDTO
	for _, q := range a.api.ListStreamQualities() {
		if q.ID == "2160p60" {
			q := q
			fourK = &q
		}
	}
	require.NotNil(t, fourK, "the 4K60 preset is offered")
	require.Equal(t, 3840, fourK.Width)
	require.Equal(t, 60, fourK.FPS)

	require.NoError(t, a.api.StartStream("screen_1", "screen", "2160p60"))

	// the encoder is never left without a bitrate: the stats name the preset from the start, before
	// any unit is published and before the rate control's first window has closed.
	atStart, err := a.api.CallStreamStats("screen_1")
	require.NoError(t, err)
	require.Positive(t, atStart.SendKbps, "the rate control gives the encoder a bitrate at the start")
	require.Equal(t, fourK.BitrateKbps, atStart.SendKbps, "the starting bitrate is the preset")

	// the viewer's interface hears width, height, fps and the preset, not just a bitrate
	require.Eventually(t, func() bool {
		info, ok := ann.latest("screen_1")
		return ok && info.QualityID == "2160p60" && info.Width == 3840 && info.Height == 2160 && info.FPS == 60
	}, 20*time.Second, 50*time.Millisecond, "the viewer was not told the stream's quality")

	// the viewer's keyframe request is served by the broadcaster: take the count before the viewer
	// asks, so a serve from an earlier moment cannot pass for this request.
	servedBefore, err := a.api.CallStreamStats("screen_1")
	require.NoError(t, err)
	sink := watch(t, a, b, "screen_1")

	// units of the capture budget arrive whole: one datagram each, nothing split or dropped
	budget := a.api.CaptureRTPBudget("screen_1")
	sentBefore, err := a.api.CallStreamStats("screen_1")
	require.NoError(t, err)
	deliveredBefore, err := b.api.CallStreamStats("screen_1")
	require.NoError(t, err)
	const units = 40
	start := sink.count()
	for i := 0; i < units; i++ {
		a.api.PublishCaptureRTP("screen", screenFrame(nextStreamSeq(), budget))
		time.Sleep(5 * time.Millisecond)
	}
	require.Eventually(t, func() bool { return sink.count()-start >= units/2 }, 20*time.Second, 20*time.Millisecond,
		"the viewer got %d of %d units at the capture budget", sink.count()-start, units)
	for _, p := range sink.units()[start:] {
		require.Len(t, p, budget, "a capture unit of the budget arrives whole")
	}

	sent, err := a.api.CallStreamStats("screen_1")
	require.NoError(t, err)
	require.True(t, sent.Own, "the broadcaster knows the stream is its own")
	require.GreaterOrEqual(t, sent.UnitsSent, sentBefore.UnitsSent+uint64(units), "the broadcaster counts what it sent")
	require.Greater(t, sent.SendKbps, 0, "the rate control gives the encoder a bitrate")
	received, err := b.api.CallStreamStats("screen_1")
	require.NoError(t, err)
	require.False(t, received.Own)
	require.GreaterOrEqual(t, received.Delivered, deliveredBefore.Delivered+uint64(units/2), "the viewer counts what it played")
	require.Eventually(t, func() bool {
		// re-read: the keyframe request arrives asynchronously, the snapshot above never changes
		st, err := a.api.CallStreamStats("screen_1")
		return err == nil && st.KeyframesServed > servedBefore.KeyframesServed
	}, 10*time.Second, 50*time.Millisecond,
		"the viewer's keyframe request reached the broadcaster")
	require.Eventually(t, func() bool { return enc.requests() > 0 }, 10*time.Second, 50*time.Millisecond,
		"the rate control or a keyframe request reached the app's own encoder")

	// the quality changes on the fly: the viewer hears the new preset, frames go on
	require.NoError(t, a.api.UpdateStreamQuality("screen_1", "720p30"))
	require.Eventually(t, func() bool {
		info, ok := ann.latest("screen_1")
		return ok && info.QualityID == "720p30" && info.Width == 1280 && info.Height == 720
	}, 20*time.Second, 50*time.Millisecond, "the viewer was not told about the quality change")
	require.Contains(t, b.api.GetCallRoster().Streams, "screen_1", "the live roster keeps the stream")

	// the stop is clean: the viewer hears the stream closed and its slot is released
	require.NoError(t, a.api.StopScreenShare("screen_1"))
	require.Eventually(t, func() bool { return ann.closed("screen_1") }, 20*time.Second, 50*time.Millisecond,
		"the viewer was not told the stream ended")
	require.Eventually(t, func() bool { return len(b.api.GetCallSlots()) == 0 }, 20*time.Second, 50*time.Millisecond,
		"the viewer's playback slot is still held after the stream ended")

	// a new share in the same call works, and is announced to the same viewer
	require.NoError(t, a.api.StartStream("screen_2", "screen", "720p30"))
	require.NoError(t, b.api.WatchStream("screen_2"))
	require.Eventually(t, func() bool {
		info, ok := ann.latest("screen_2")
		return ok && info.QualityID == "720p30"
	}, 20*time.Second, 50*time.Millisecond, "the restarted share was not announced")
	sink2 := &videoSink{}
	sink2.attach(t, b)
	require.Eventually(t, func() bool {
		a.api.PublishCaptureRTP("screen", screenFrame(nextStreamSeq(), a.api.CaptureRTPBudget("screen_2")))
		return sink2.count() > 0
	}, 20*time.Second, 50*time.Millisecond, "the restarted share reaches the viewer")
	require.NoError(t, a.api.StopScreenShare("screen_2"))

	require.NoError(t, a.api.LeaveCall())
	require.NoError(t, b.api.LeaveCall())
}

// The desktop use of a stream: a voice room of a space, three desktops, one shows the screen and
// both others watch. The units reach both viewers and the statistics of each side are the live
// ones (CALLS-DESKTOP-1 step 1, part 3).
func TestV2RoomScreenShareReachesTwoViewers(t *testing.T) {
	r := newV2Room(t)
	a, b, c := r.peers[0], r.peers[1], r.peers[2]
	for i := 0; i < len(r.peers); i++ {
		for j := i + 1; j < len(r.peers); j++ {
			befriend(t, r.peers[i], r.peers[j])
		}
	}
	g, err := a.api.CreateGroup("Команда", "рабочий чат", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "two in the space", func() bool {
		for _, p := range []*v2Peer{a, b} {
			ms, err := p.api.ListGroupMembers(g.ID)
			if err != nil || len(ms) != 2 {
				return false
			}
		}
		return true
	})
	inv, err = a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = c.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "three in the space", func() bool {
		for _, p := range r.peers {
			ms, err := p.api.ListGroupMembers(g.ID)
			if err != nil || len(ms) != 3 {
				return false
			}
		}
		return true
	})
	ch, err := a.api.ChatChannelSave(ChatRef{Kind: "group", ID: g.ID}, ChannelSpec{ID: "room", Name: "Голосовая", Voice: true})
	require.NoError(t, err)
	started, err := a.api.StartRoomCall(g.ID, ch.ID)
	require.NoError(t, err)
	eventually(t, "the room is live for the others", func() bool {
		for _, p := range []*v2Peer{b, c} {
			call, ok := roomCall(t, p, g.ID, ch.ID)
			if !ok || call.CallID != started.CallID {
				return false
			}
		}
		return true
	})
	for _, p := range []*v2Peer{b, c} {
		call, err := p.api.StartRoomCall(g.ID, ch.ID)
		require.NoError(t, err)
		require.Equal(t, started.CallID, call.CallID, "a click joins the call that is going on")
		_, err = p.api.JoinCall(call.CallID, call.Coordinator)
		require.NoError(t, err)
	}
	_, err = a.api.JoinCall(started.CallID, started.Coordinator)
	require.NoError(t, err)
	for _, p := range r.peers {
		require.NoError(t, p.api.KeepRoomCallAlive(g.ID, ch.ID, started.CallID, started.Coordinator))
	}
	eventually(t, "three in the media call", func() bool {
		for _, p := range r.peers {
			if len(p.api.GetCallRoster().Members) != 3 {
				return false
			}
		}
		return true
	})
	for _, p := range r.peers {
		for _, q := range r.peers {
			if p != q {
				connect(t, p, q)
			}
		}
	}

	require.NoError(t, a.api.SetUploadCapacity(35000))
	require.NoError(t, a.api.StartStream("screen_1", "screen", "2160p60"))
	require.NoError(t, b.api.WatchStream("screen_1"))
	require.NoError(t, c.api.WatchStream("screen_1"))

	sinks := map[*v2Peer]*videoSink{b: &videoSink{}, c: &videoSink{}}
	for p, s := range sinks {
		s.attach(t, p)
	}
	budget := a.api.CaptureRTPBudget("screen_1")
	const units = 10
	require.Eventually(t, func() bool {
		for i := 0; i < units; i++ {
			a.api.PublishCaptureRTP("screen", screenFrame(nextStreamSeq(), budget))
		}
		for _, s := range sinks {
			if s.count() < units {
				return false
			}
		}
		return true
	}, 20*time.Second, 50*time.Millisecond, "both viewers get units of the shared screen")

	for _, p := range []*v2Peer{b, c} {
		st, err := p.api.CallStreamStats("screen_1")
		require.NoError(t, err)
		require.False(t, st.Own)
		require.GreaterOrEqual(t, st.Delivered, uint64(units), "the viewer counts what it played")
	}
	own, err := a.api.CallStreamStats("screen_1")
	require.NoError(t, err)
	require.True(t, own.Own)
	require.GreaterOrEqual(t, own.UnitsSent, uint64(units))

	require.NoError(t, a.api.StopScreenShare("screen_1"))
	for _, p := range r.peers {
		require.NoError(t, p.api.LeaveCall())
	}
}

// The methods the stream interface calls answer from the live call, never from the not-built
// placeholder: the quality list, the capture budget, the stream counters and a report about a
// member (CALLS-DESKTOP-1 step 1, part 3).
func TestV2StreamMethodsAreLive(t *testing.T) {
	a, b := newV2Pair(t)
	befriend(t, a, b)
	secret := call.NewInviteSecret()
	_, err := a.api.JoinCall(secret, "")
	require.NoError(t, err)
	_, err = b.api.JoinCall(secret, peerIDOf(t, a).String())
	require.NoError(t, err)
	eventually(t, "each side sees the other", func() bool {
		return rosterHas(a.api.GetCallRoster(), peerIDOf(t, b).String()) &&
			rosterHas(b.api.GetCallRoster(), peerIDOf(t, a).String())
	})

	qualities := a.api.ListStreamQualities()
	require.NotEmpty(t, qualities, "the presets come from the live table")
	var fourK bool
	for _, q := range qualities {
		if q.ID == "2160p60" && q.Width == 3840 && q.Height == 2160 && q.FPS == 60 {
			fourK = true
		}
	}
	require.True(t, fourK, "4K60 is one of the live presets")

	require.Positive(t, a.api.CaptureRTPBudget("screen_1"), "the capture budget is a real number")
	require.Error(t, a.api.UpdateStreamQuality("no-such-stream", "720p30"), "a quality change of a stream that is not ours fails")
	require.NotErrorIs(t, a.api.UpdateStreamQuality("no-such-stream", "720p30"), ErrV2NotBuilt)

	idle, err := a.api.CallStreamStats("screen_1")
	require.NoError(t, err, "the counters are live even before the first unit: zero, not a refusal")
	require.False(t, idle.Own)
	require.Zero(t, idle.UnitsSent)

	require.NoError(t, a.api.StartStream("screen_1", "screen", "720p30"))
	st, err := a.api.CallStreamStats("screen_1")
	require.NoError(t, err)
	require.True(t, st.Own)
	require.Zero(t, st.UnitsSent, "nothing has been captured yet")

	// a report about a member is a live action of the call (the target is not ourselves)
	require.NoError(t, b.api.ReportCallMember(peerIDOf(t, a).String(), "spam"))
	require.ErrorIs(t, b.api.ReportCallMember(peerIDOf(t, b).String(), "spam"), call.ErrSelfReport, "reporting one's own node is refused")
	require.NotErrorIs(t, b.api.ReportCallMember(peerIDOf(t, b).String(), "spam"), ErrV2NotBuilt)

	require.NoError(t, a.api.StopScreenShare("screen_1"))
	require.NoError(t, a.api.LeaveCall())
	require.NoError(t, b.api.LeaveCall())
}

// The capture budget is the largest RTP packet that travels to the first relay as one datagram:
// that is what the app's own screen capture uses as its MTU. A v2 session carries 1232 bytes, so
// the budget must be the v2 one, smaller than the v1 figure the media layer was written for: a
// v1-sized unit is split into two datagrams.
func TestV2CaptureBudgetFitsTheV2Datagram(t *testing.T) {
	a, b := newV2Pair(t)
	befriend(t, a, b)
	secret := call.NewInviteSecret()
	_, err := a.api.JoinCall(secret, "")
	require.NoError(t, err)
	_, err = b.api.JoinCall(secret, peerIDOf(t, a).String())
	require.NoError(t, err)
	eventually(t, "each side sees the other", func() bool {
		return rosterHas(a.api.GetCallRoster(), peerIDOf(t, b).String()) &&
			rosterHas(b.api.GetCallRoster(), peerIDOf(t, a).String())
	})
	require.NoError(t, a.api.StartStream("screen_1", "screen", "2160p60"))
	sink := watch(t, a, b, "screen_1")

	budget := a.api.CaptureRTPBudget("screen_1")
	require.Less(t, budget, media.VideoUnitBudget(len("screen_1")),
		"the v2 budget leaves the difference between the v1 QUIC datagram and the v2 one free")

	delivered := sink.count()
	const units = 20
	for i := 0; i < units; i++ {
		a.api.PublishCaptureRTP("screen", screenFrame(nextStreamSeq(), budget))
		time.Sleep(10 * time.Millisecond)
	}
	require.Eventually(t, func() bool { return sink.count()-delivered >= units*4/5 }, 20*time.Second, 20*time.Millisecond,
		"the viewer got %d of %d units", sink.count()-delivered, units)
	for _, p := range sink.units()[delivered:] {
		require.Len(t, p, budget, "a capture unit of the budget arrives whole")
	}

	require.NoError(t, a.api.StopScreenShare("screen_1"))
	require.NoError(t, a.api.LeaveCall())
	require.NoError(t, b.api.LeaveCall())
}

// A narrow link on the v2 path: the viewer reports its loss over the live sessions, and the
// broadcaster's rate control cuts the encoder's bitrate. The media format is v1's inside the
// sealed sessions, so the measured behaviour of the call layer is the one T9.5 saw; what this test
// adds is that the report path exists on v2 (the reports are lossy datagrams of call/2).
func TestV2NarrowLinkSlowsTheBroadcaster(t *testing.T) {
	a, b := newV2Pair(t)
	befriend(t, a, b)
	secret := call.NewInviteSecret()
	_, err := a.api.JoinCall(secret, "")
	require.NoError(t, err)
	_, err = b.api.JoinCall(secret, peerIDOf(t, a).String())
	require.NoError(t, err)
	eventually(t, "each side sees the other", func() bool {
		return rosterHas(a.api.GetCallRoster(), peerIDOf(t, b).String()) &&
			rosterHas(b.api.GetCallRoster(), peerIDOf(t, a).String())
	})
	require.NoError(t, a.api.SetUploadCapacity(12000))
	enc := &capture{}
	require.NoError(t, a.api.SetCaptureEncoder("screen", enc))
	require.NoError(t, a.api.StartStream("screen_1", "screen", "1080p60"))
	watch(t, a, b, "screen_1")

	// the rate control picks a bitrate once the viewer's path is known
	require.Eventually(t, func() bool {
		publish(t, a, "screen_1", 5)
		st, err := a.api.CallStreamStats("screen_1")
		return err == nil && st.SendKbps > 0
	}, 20*time.Second, 100*time.Millisecond, "the rate control did not give the stream a bitrate")
	before, err := a.api.CallStreamStats("screen_1")
	require.NoError(t, err)

	// a narrow link: 40% of the datagrams of every session are lost (video and the lossy reports;
	// the control stream is not affected)
	b.setLoss(0.4)
	a.setLoss(0.4)
	require.Eventually(t, func() bool {
		publish(t, a, "screen_1", 5)
		st, err := a.api.CallStreamStats("screen_1")
		if err != nil {
			return false
		}
		return st.SendKbps > 0 && st.SendKbps < before.SendKbps
	}, 30*time.Second, 200*time.Millisecond,
		"the rate control did not react to the narrow link (before %d kbps)", before.SendKbps)

	after, err := a.api.CallStreamStats("screen_1")
	require.NoError(t, err)
	t.Logf("the broadcaster cut its rate: %d -> %d kbps", before.SendKbps, after.SendKbps)

	// the viewer's own counters show the loss the report was made from
	require.Eventually(t, func() bool {
		publish(t, a, "screen_1", 5)
		v, err := b.api.CallStreamStats("screen_1")
		if err != nil {
			return false
		}
		return v.Lost > 0 || v.Nacked > 0 || v.Recovered > 0
	}, 30*time.Second, 100*time.Millisecond, "the viewer's stats show no loss on the narrow link")

	require.NoError(t, a.api.StopScreenShare("screen_1"))
	require.NoError(t, a.api.LeaveCall())
	require.NoError(t, b.api.LeaveCall())
}

// The capture budget and the ring buffers do not grow with the time a stream runs. The soak runs
// only when asked: ECHOFOG_STREAM_SOAK=10m go test ./pkg/api/node -run TestV2ScreenShareSoak -v.
// The report of CALLS-DESKTOP-1 step 1, part 3 carries the numbers of the 10-minute run.
func TestV2ScreenShareSoak(t *testing.T) {
	d := soakDuration()
	if d == 0 {
		t.Skip("set ECHOFOG_STREAM_SOAK=10m to run the soak")
	}
	a, b := newV2Pair(t)
	befriend(t, a, b)
	secret := call.NewInviteSecret()
	_, err := a.api.JoinCall(secret, "")
	require.NoError(t, err)
	_, err = b.api.JoinCall(secret, peerIDOf(t, a).String())
	require.NoError(t, err)
	eventually(t, "each side sees the other", func() bool {
		return rosterHas(a.api.GetCallRoster(), peerIDOf(t, b).String()) &&
			rosterHas(b.api.GetCallRoster(), peerIDOf(t, a).String())
	})
	require.NoError(t, a.api.SetUploadCapacity(35000))
	require.NoError(t, a.api.StartStream("screen_1", "screen", "2160p60"))
	sink := watch(t, a, b, "screen_1")

	budget := a.api.CaptureRTPBudget("screen_1")
	deadline := time.Now().Add(d)
	start := time.Now()
	var sent uint64
	var lastLog time.Time
	var baseHeap uint64
	var baseGoroutines int
	for time.Now().Before(deadline) {
		// 4K60 of the call layer: about 3500 datagrams a second
		for i := 0; i < 35; i++ {
			a.api.PublishCaptureRTP("screen", screenFrame(nextStreamSeq(), budget))
			sent++
		}
		time.Sleep(10 * time.Millisecond)
		if time.Since(lastLog) >= 30*time.Second {
			lastLog = time.Now()
			st, err := a.api.CallStreamStats("screen_1")
			require.NoError(t, err)
			got, err := b.api.CallStreamStats("screen_1")
			require.NoError(t, err)
			if baseHeap == 0 {
				// the first half-minute fills the buffers and the first maps: measure after it
				runtime.GC()
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				baseHeap, baseGoroutines = m.HeapAlloc, runtime.NumGoroutine()
			}
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			t.Logf("soak %s: sent %d, video fragments %d, dropped %d, failed %d; viewer delivered %d, lost %d, recovered %d; heap %d MiB, goroutines %d",
				time.Since(start).Round(time.Second), st.UnitsSent, st.VideoSent, st.VideoDropped, st.VideoFailed,
				got.Delivered, got.Lost, got.Recovered, m.HeapAlloc>>20, runtime.NumGoroutine())
		}
	}
	runtime.GC()
	var end runtime.MemStats
	runtime.ReadMemStats(&end)
	if baseHeap > 0 {
		t.Logf("soak %s: heap %d MiB -> %d MiB, goroutines %d -> %d",
			d, baseHeap>>20, end.HeapAlloc>>20, baseGoroutines, runtime.NumGoroutine())
		require.Less(t, end.HeapAlloc, baseHeap+(64<<20), "the heap grew by more than 64 MiB over the soak")
		require.LessOrEqual(t, runtime.NumGoroutine(), baseGoroutines+8, "goroutines grew over the soak")
	}
	require.Greater(t, sink.count(), 0, "the viewer played something during the soak")
	require.NoError(t, a.api.StopScreenShare("screen_1"))
	require.NoError(t, a.api.LeaveCall())
	require.NoError(t, b.api.LeaveCall())
}

// soakDuration reads ECHOFOG_STREAM_SOAK (” or '0': the soak is skipped).
func soakDuration() time.Duration {
	v := os.Getenv("ECHOFOG_STREAM_SOAK")
	if v == "" {
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0
	}
	return d
}
