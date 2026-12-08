//go:build !android && !ios

package call

import (
	"sync"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/videolayer"
)

// refEnc stands for an encoder that can invalidate references.
type refEnc struct {
	fakeEncoder
	rmu    sync.Mutex
	asked  []uint32
	cannot bool
	off    bool // the device cannot
}

func (e *refEnc) RefRecovery() bool {
	e.rmu.Lock()
	defer e.rmu.Unlock()
	return !e.off
}

func (e *refEnc) setOff(off bool) {
	e.rmu.Lock()
	defer e.rmu.Unlock()
	e.off = off
}

func (e *refEnc) InvalidateRefs(after uint32) bool {
	e.rmu.Lock()
	defer e.rmu.Unlock()
	e.asked = append(e.asked, after)
	return !e.cannot
}

func (e *refEnc) got() []uint32 {
	e.rmu.Lock()
	defer e.rmu.Unlock()
	return append([]uint32(nil), e.asked...)
}

func refAsk(cm *CallManager, from types.PeerID, after, seen uint32, now time.Time) {
	cm.mu.Lock()
	cm.handleRefInvalidateLocked(cm.activeRoom, from, signaling.RefInvalidatePayload{StreamID: "s1", AfterTS: after, SeenTS: seen}, now)
	cm.unlockAndFlush()
}

func refUpOf(cm *CallManager) refUpState {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	if s := cm.activeRoom.refUp["s1"]; s != nil {
		return *s
	}
	return refUpState{}
}

func TestRefInvalidate_IsMemberOnly(t *testing.T) {
	assert.True(t, memberOnly(signaling.ActionRefInvalidate))
}

// A relay takes the signal from its child on the stream only, and passes the oldest after_ts of its
// children up, at most once in 100 ms.
func TestRefInvalidate_ARelayPassesTheOldestUpOncePerInterval(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	relayChain(t, nodes)
	r := nodes[1].cm
	clk := &rwClock{t: time.Now().Add(10 * time.Second)}
	r.mu.Lock()
	r.now = clk.now
	r.mu.Unlock()
	tick := func() {
		r.mu.Lock()
		r.keyframeTickLocked(r.activeRoom, clk.now())
		r.unlockAndFlush()
	}

	refAsk(r, nodes[0].id, 9000, 9000, clk.now())
	assert.Zero(t, refUpOf(r).sends, "not from our child")

	refAsk(r, nodes[2].id, 90000, 99000, clk.now())
	u := refUpOf(r)
	require.Equal(t, 1, u.sends, "the first goes up at once")
	assert.Equal(t, uint32(90000), u.sentAfter)

	clk.advance(20 * time.Millisecond)
	refAsk(r, nodes[2].id, 96000, 99000, clk.now())
	refAsk(r, nodes[2].id, 93000, 100500, clk.now())
	refAsk(r, nodes[2].id, 94500, 99000, clk.now())
	clk.advance(30 * time.Millisecond)
	tick()
	assert.Equal(t, 1, refUpOf(r).sends, "inside the interval")
	clk.advance(60 * time.Millisecond)
	tick()
	u = refUpOf(r)
	require.Equal(t, 2, u.sends)
	assert.Equal(t, uint32(93000), u.sentAfter, "the oldest of those held")
	assert.Equal(t, uint32(100500), u.sentSeen)
	clk.advance(200 * time.Millisecond)
	tick()
	assert.Equal(t, 2, refUpOf(r).sends, "nothing held, nothing sent")
}

// Timestamps wrap: the oldest is the oldest as RFC 3550 compares them.
func TestRefInvalidate_TheOldestAcrossAWrap(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	relayChain(t, nodes)
	r := nodes[1].cm
	now := time.Now().Add(10 * time.Second)
	refAsk(r, nodes[2].id, 100, 100, now)
	refAsk(r, nodes[2].id, 200, 200, now.Add(time.Millisecond))
	refAsk(r, nodes[2].id, 0xffffff00, 200, now.Add(2*time.Millisecond))
	assert.Equal(t, uint32(0xffffff00), refUpOf(r).after)
}

func TestRefInvalidate_AChildGetsFourASecond(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	relayChain(t, nodes)
	r := nodes[1].cm
	now := time.Now().Add(10 * time.Second)
	for i := 0; i < 6; i++ {
		refAsk(r, nodes[2].id, uint32(90000-i), 99000, now.Add(time.Duration(i)*150*time.Millisecond))
	}
	assert.Equal(t, 4, refUpOf(r).sends)
	refAsk(r, nodes[2].id, 80000, 99000, now.Add(1100*time.Millisecond))
	assert.Equal(t, 5, refUpOf(r).sends, "the next second")
}

// refSource is nodes[0] broadcasting s1 to nodes[1] with enc as its encoder. The room ticks are held: a tick after
// the stream is there asks a periodic key picture for its buffer, and what a viewer asks then waits two seconds.
func refSource(t *testing.T, enc LocalEncoder) ([]*testNode, func(ts uint32, base *uint32)) {
	t.Helper()
	nodes, _, m := signedRoom(t, 2)
	holdTicks(t, m, nodes...)
	b := nodes[0].cm
	b.SetLocalEncoder(bridge.RoleScreen, enc)
	kfStream(t, nodes, nodes[1])
	b.mu.Lock()
	b.activeRoom.localByRole[bridge.RoleScreen] = "s1"
	b.mu.Unlock()
	seq := uint16(0)
	publish := func(ts uint32, base *uint32) {
		seq++
		p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 112, SequenceNumber: seq, Timestamp: ts, SSRC: 7,
			Extension: true, ExtensionProfile: 0xBEDE}, Payload: []byte{0x41, 1, 2, 3}}
		require.NoError(t, p.Header.SetExtension(videolayer.ExtensionID, videolayer.Mark{Count: 1, Start: true, End: true}.Data()))
		if base != nil {
			require.NoError(t, p.Header.SetExtension(videolayer.RecoveryID, videolayer.RecoveryData(*base)))
		}
		raw, err := p.Marshal()
		require.NoError(t, err)
		b.PublishLocalRTP(bridge.RoleScreen, raw)
	}
	return nodes, publish
}

func TestRefInvalidate_TheBroadcasterAsksItsEncoder(t *testing.T) {
	enc := &refEnc{}
	nodes, publish := refSource(t, enc)
	b := nodes[0].cm
	publish(500000, nil)
	before := b.KeyframesServed()
	refAsk(b, nodes[1].id, 497000, 498500, time.Now())
	assert.Equal(t, []uint32{497000}, enc.got())
	assert.Equal(t, before, b.KeyframesServed())

	// the recovery frame goes: what asked before having seen it is covered by it
	base := uint32(497000)
	publish(501500, &base)
	refAsk(b, nodes[1].id, 498500, 500000, time.Now())
	assert.Len(t, enc.got(), 1, "covered by the recovery frame that went")
	// one that saw it and still asks lacks it or what came after
	publish(503000, nil)
	refAsk(b, nodes[1].id, 498500, 503000, time.Now())
	assert.Len(t, enc.got(), 2)
	// and one that lacks more than it was coded from is not covered
	refAsk(b, nodes[1].id, 495500, 500000, time.Now())
	assert.Len(t, enc.got(), 3)
	assert.Equal(t, before, b.KeyframesServed())
}

func TestRefInvalidate_WhatCannotBeServedGetsAKeyframe(t *testing.T) {
	for name, c := range map[string]struct {
		enc   *refEnc
		after uint32
		asked int
	}{
		"older than two seconds": {&refEnc{}, 500000 - 180001, 0},
		"the encoder says no":    {&refEnc{cannot: true}, 497000, 1},
		"the device cannot":      {&refEnc{off: true}, 497000, 0},
	} {
		t.Run(name, func(t *testing.T) {
			nodes, publish := refSource(t, c.enc)
			b := nodes[0].cm
			publish(500000, nil)
			before := b.KeyframesServed()
			refAsk(b, nodes[1].id, c.after, 500000, time.Now())
			serveGathered(b)
			assert.Equal(t, before+1, b.KeyframesServed())
			assert.Len(t, c.enc.got(), c.asked)
		})
	}
}

func TestRefInvalidate_AStrangerDoesNotReachTheEncoder(t *testing.T) {
	enc := &refEnc{}
	nodes, publish := refSource(t, enc)
	publish(500000, nil)
	refAsk(nodes[0].cm, types.PeerID{9, 9}, 497000, 498500, time.Now())
	assert.Empty(t, enc.got())
}

// End to end over the call: the announcement says the stream can recover, the viewer's dispatcher
// is told, and its signal reaches the broadcaster's encoder.
func TestRefInvalidate_FromAViewerToTheEncoder(t *testing.T) {
	nodes, _, _ := signedRoom(t, 2)
	b, v := nodes[0].cm, nodes[1].cm
	enc := &refEnc{}
	b.SetLocalEncoder(bridge.RoleScreen, enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.StartStream("s1", "screen", q))
	require.Eventually(t, func() bool { v.mu.RLock(); defer v.mu.RUnlock(); _, ok := v.activeRoom.announces["s1"]; return ok }, 3*time.Second, 10*time.Millisecond)
	require.NoError(t, v.WatchStream("s1"))
	require.Eventually(t, func() bool {
		sm, ok := b.StreamTree("s1")
		return ok && sm.ParentMap[nodes[1].id] == nodes[0].id
	}, 3*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		v.mu.RLock()
		defer v.mu.RUnlock()
		_, up := v.activeRoom.StreamEngine.GetUpstream("s1", nodes[1].id)
		return up && v.activeRoom.Dispatcher.RefRecovery("s1")
	}, 3*time.Second, 10*time.Millisecond, "the viewer learns that the stream can recover")
	b.PublishLocalRTP(bridge.RoleScreen, unit(1, 1000))
	v.mu.RLock()
	ask := v.activeRoom.Dispatcher.OnRefInvalidate
	v.mu.RUnlock()
	require.NotNil(t, ask)
	ask("s1", 0, 0)
	require.Eventually(t, func() bool { return len(enc.got()) > 0 || func() bool { _, k := enc.counts(); return k > 0 }() }, 3*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool { return len(enc.got()) == 1 }, 3*time.Second, 10*time.Millisecond)
}

// A relay that watches the stream it relays asks within the same interval as it passes its
// children's asks up: one signal to its parent.
func TestRefInvalidate_ARelaysOwnAskIsMergedWithItsChildrens(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	relayChain(t, nodes)
	r := nodes[1].cm
	clk := &rwClock{t: time.Now().Add(10 * time.Second)}
	r.mu.Lock()
	r.now = clk.now
	r.mu.Unlock()
	refAsk(r, nodes[2].id, 90000, 99000, clk.now())
	require.Equal(t, 1, refUpOf(r).sends)
	clk.advance(20 * time.Millisecond)
	r.sendRefInvalidate("s1", 87000, 99000)
	assert.Equal(t, 1, refUpOf(r).sends, "not a second signal inside the interval")
	clk.advance(100 * time.Millisecond)
	r.mu.Lock()
	r.keyframeTickLocked(r.activeRoom, clk.now())
	r.unlockAndFlush()
	u := refUpOf(r)
	require.Equal(t, 2, u.sends)
	assert.Equal(t, uint32(87000), u.sentAfter)
}

// The app announces a stream before its capture's encoder exists: setting the encoder announces
// what it can, and taking it away takes that back.
func TestRefInvalidate_AnEncoderSetLaterIsAnnounced(t *testing.T) {
	nodes, _, _ := signedRoom(t, 2)
	b, v := nodes[0].cm, nodes[1].cm
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.StartStream("s1", "screen", q))
	can := func() bool {
		v.mu.RLock()
		defer v.mu.RUnlock()
		_, known := v.activeRoom.announces["s1"]
		return known && v.activeRoom.Dispatcher.RefRecovery("s1")
	}
	require.Eventually(t, func() bool { v.mu.RLock(); defer v.mu.RUnlock(); _, ok := v.activeRoom.announces["s1"]; return ok }, 3*time.Second, 10*time.Millisecond)
	assert.False(t, can())
	b.SetLocalEncoder(bridge.RoleScreen, &refEnc{})
	require.Eventually(t, can, 3*time.Second, 10*time.Millisecond)
	b.SetLocalEncoder(bridge.RoleScreen, nil)
	require.Eventually(t, func() bool { return !can() }, 3*time.Second, 10*time.Millisecond)
}

// A keyframe sent after what the asker had seen answers it too: another is not made for it. One
// that had seen it and still asks is served as any other.
func TestRefInvalidate_AKeyframeOnItsWayCovers(t *testing.T) {
	enc := &refEnc{cannot: true}
	nodes, publish := refSource(t, enc)
	b := nodes[0].cm
	publish(500000, nil)
	p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 112, SequenceNumber: 100, Timestamp: 501500, SSRC: 7,
		Extension: true, ExtensionProfile: 0xBEDE}, Payload: []byte{0x65, 1, 2, 3}}
	require.NoError(t, p.Header.SetExtension(videolayer.ExtensionID, videolayer.Mark{Count: 1, Start: true, End: true, Key: true}.Data()))
	raw, err := p.Marshal()
	require.NoError(t, err)
	b.PublishLocalRTP(bridge.RoleScreen, raw)
	publish(503000, nil)
	before := b.KeyframesServed()
	refAsk(b, nodes[1].id, 497000, 500000, time.Now())
	time.Sleep(50 * time.Millisecond)
	assert.Empty(t, enc.got())
	assert.Equal(t, before, b.KeyframesServed())
	refAsk(b, nodes[1].id, 497000, 503000, time.Now())
	require.Eventually(t, func() bool { return len(enc.got()) == 1 }, time.Second, 5*time.Millisecond)
}

// An encoder that stops being able to recover, after a call its driver refused or with its layers
// gone, is announced as such without anyone setting it again; and announced again when it can.
func TestRefInvalidate_AnEncoderThatNoLongerCanIsAnnounced(t *testing.T) {
	nodes, _, _ := signedRoom(t, 2)
	b, v := nodes[0].cm, nodes[1].cm
	enc := &refEnc{}
	b.SetLocalEncoder(bridge.RoleScreen, enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.StartStream("s1", "screen", q))
	can := func() bool {
		v.mu.RLock()
		defer v.mu.RUnlock()
		return v.activeRoom.Dispatcher.RefRecovery("s1")
	}
	require.Eventually(t, can, 3*time.Second, 10*time.Millisecond)
	enc.setOff(true)
	require.Eventually(t, func() bool { return !can() }, 2*time.Second, 10*time.Millisecond)
	enc.setOff(false)
	require.Eventually(t, can, 2*time.Second, 10*time.Millisecond)
}

// rttPort is a mesh port that knows the round trip to every peer.
type rttPort struct {
	meshPort
	rtt time.Duration
}

func (p rttPort) PathRTT(types.PeerID) (time.Duration, bool) { return p.rtt, true }

// A relay passes a ref_invalidate up only when the recovery frame can come back within the
// encoder's window, by what the child has seen and the two round trips; else it asks for a keyframe.
func TestRefInvalidate_ARelayChecksTheWindowItself(t *testing.T) {
	for name, c := range map[string]struct {
		frames int // between after_ts and seen_ts
		rtt    time.Duration
		goesUp bool
	}{
		"within":                       {10, 0, true},
		"already past":                 {20, 0, false},
		"past once the trips are made": {10, 100 * time.Millisecond, false},
	} {
		t.Run(name, func(t *testing.T) {
			nodes, _, m := signedRoom(t, 3)
			relayChain(t, nodes)
			r := nodes[1].cm
			clk := &rwClock{t: time.Now().Add(10 * time.Second)}
			r.mu.Lock()
			r.now = clk.now
			r.sender = rttPort{meshPort{m, nodes[1].id}, c.rtt}
			r.mu.Unlock()
			refAsk(r, nodes[2].id, 90000, 90000+uint32(c.frames)*1500, clk.now())
			r.mu.RLock()
			keyframe := !r.activeRoom.keyframeSent["s1"].IsZero()
			r.mu.RUnlock()
			assert.Equal(t, c.goesUp, refUpOf(r).sends == 1, "passed up")
			assert.Equal(t, !c.goesUp, keyframe, "a keyframe asked for instead")
		})
	}
}

// A viewer knows from the stream's tree whether it is behind a relay.
func TestRefInvalidate_AViewerBehindARelayKnowsIt(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	for _, nd := range nodes[1:] {
		relayChainOn(t, nodes, nd.cm)
		nd.cm.mu.Lock()
		nd.cm.activeRoom.announces["s1"] = signaling.StreamAnnouncePayload{StreamID: "s1", Broadcaster: nodes[0].id,
			Width: 1920, Height: 1080, FPS: 60, RefRecovery: true}
		nd.cm.mu.Unlock()
	}
	behind := func(i int) bool {
		cm := nodes[i].cm
		cm.mu.RLock()
		defer cm.mu.RUnlock()
		return cm.activeRoom.Dispatcher.RefBehindRelay("s1")
	}
	require.Eventually(t, func() bool { return behind(2) }, 2*time.Second, 10*time.Millisecond)
	assert.False(t, behind(1), "the relay itself is fed by the broadcaster")
}
