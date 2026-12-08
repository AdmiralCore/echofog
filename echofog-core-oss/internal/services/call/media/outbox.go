package media

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// FrameSender is the transport port the media layer sends through. SendRawFrame is reliable
// (signaling), SendUnreliableFrame is best-effort (media datagrams).
type FrameSender = transport.FrameSender

// TrafficClass orders outbound frames: control beats audio, audio beats video.
type TrafficClass int

const (
	ClassControl TrafficClass = iota
	ClassAudio
	ClassVideo
)

const (
	controlQueueLen = 256
	audioQueueLen   = 256
	videoQueueLen   = 1024
)

type outFrame struct {
	kind    transport.Kind
	payload []byte
}

type peerQueue struct {
	control chan outFrame
	audio   chan outFrame
	video   *videoQueue
	cancel  context.CancelFunc
	// lastFlush is when the video of this peer was last flushed (the worker's own).
	lastFlush time.Time
}

// videoItem is a queued video packet with the time it was queued, its layer and the frame it belongs
// to: what is dropped for age is dropped by whole frames, with their parity.
type videoItem struct {
	outFrame
	at    time.Time
	class VideoClass
	frame uint64 // 0: none (parity, retransmissions)
}

// videoQueue is the video queue of one peer: first in, first out, but with the age and the layer of
// each packet known, so that an old queue can be cut by layer instead of served stale.
type videoQueue struct {
	mu    sync.Mutex
	items []videoItem
	wake  chan struct{}
}

func newVideoQueue() *videoQueue { return &videoQueue{wake: make(chan struct{}, 1)} }

func (q *videoQueue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// age is how long the oldest packet has waited.
func (q *videoQueue) age(now time.Time) time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return 0
	}
	return now.Sub(q.items[0].at)
}

// put queues a packet. A full queue makes room for a more important packet by dropping the oldest of a
// less important layer; a packet that no layer gives way to is the one dropped (put returns false).
func (q *videoQueue) put(it videoItem) (ok, evicted bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) >= videoQueueLen {
		victim := -1
		for _, below := range []VideoClass{VideoT2, VideoT1} {
			if below <= it.class {
				break
			}
			for i, x := range q.items {
				if x.class == below {
					victim = i
					break
				}
			}
			if victim >= 0 {
				break
			}
		}
		if victim < 0 {
			return false, false
		}
		q.items = append(q.items[:victim], q.items[victim+1:]...)
		evicted = true
	}
	q.items = append(q.items, it)
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return true, evicted
}

// dropAged drops the packets of one layer that waited longer than limit, with the rest of their
// frames, and returns how many.
func (q *videoQueue) dropAged(now time.Time, limit time.Duration, class VideoClass) int {
	gone := map[uint64]bool{}
	for _, x := range q.items {
		if x.class == class && x.frame != 0 && now.Sub(x.at) > limit {
			gone[x.frame] = true
		}
	}
	kept, n := q.items[:0], 0
	for _, x := range q.items {
		if x.class == class && (now.Sub(x.at) > limit || (x.frame != 0 && gone[x.frame])) {
			n++
			continue
		}
		kept = append(kept, x)
	}
	clear(q.items[len(kept):])
	q.items = kept
	return n
}

// take hands out the next packet after the age rule: while the oldest packet waited longer than limit
// the T2 packets that did go first, then the T1 ones; and when even the base layer waited longer than
// two limits the whole queue goes (flushed) and the caller asks for a keyframe.
func (q *videoQueue) take(now time.Time, limit time.Duration) (it videoItem, ok bool, agedT2, agedT1 int, flushed bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if limit > 0 && len(q.items) > 0 && now.Sub(q.items[0].at) > limit {
		agedT2 = q.dropAged(now, limit, VideoT2)
		if len(q.items) > 0 && now.Sub(q.items[0].at) > limit {
			agedT1 = q.dropAged(now, limit, VideoT1)
		}
		if len(q.items) > 0 && now.Sub(q.items[0].at) > 2*limit {
			clear(q.items)
			q.items = q.items[:0]
			flushed = true
		}
	}
	if len(q.items) == 0 {
		return videoItem{}, false, agedT2, agedT1, flushed
	}
	it = q.items[0]
	q.items = q.items[:copy(q.items, q.items[1:])]
	return it, true, agedT2, agedT1, flushed
}

// OutboxStats counts frames per class; dropped means the peer queue was full.
type OutboxStats struct {
	Sent    [3]uint64
	Dropped [3]uint64
	Failed  [3]uint64
	// AgedT2, AgedT1 count video packets dropped for waiting too long (upper layers first), Flushes the
	// times a peer's whole video queue was dropped because even the base layer was too old.
	AgedT2, AgedT1, Flushes uint64
}

// Outbox fans frames out to peers through one worker per peer, so a slow or dead peer
// only loses its own frames and never stalls forwarding to the rest of the tree.
type Outbox struct {
	sender FrameSender
	ctx    context.Context
	cancel context.CancelFunc

	mu    sync.Mutex
	peers map[types.PeerID]*peerQueue

	sent, dropped, failed   [3]atomic.Uint64
	agedT2, agedT1, flushes atomic.Uint64

	// limitFor is the age at which queued video is cut, per peer (150 ms on a direct path, 250 ms
	// through a relay); onFlush is told when a peer's video queue was flushed.
	limitFor atomic.Pointer[func(types.PeerID) time.Duration]
	onFlush  atomic.Pointer[func(types.PeerID)]

	// Drops and failed sends happen per frame on a bad link, so they are logged through lim.
	log *slog.Logger
	lim *calllog.Limiter
}

func NewOutbox(sender FrameSender) *Outbox {
	ctx, cancel := context.WithCancel(context.Background())
	return &Outbox{
		sender: sender, ctx: ctx, cancel: cancel, peers: make(map[types.PeerID]*peerQueue),
		log: slog.Default().With("component", "call-media"), lim: calllog.New(calllog.Every),
	}
}

// className names a traffic class in logs.
func className(c TrafficClass) string {
	switch c {
	case ClassControl:
		return "control"
	case ClassAudio:
		return "audio"
	default:
		return "video"
	}
}

// Send enqueues without blocking; it returns false if the frame was dropped.
func (o *Outbox) Send(peer types.PeerID, class TrafficClass, kind transport.Kind, payload []byte) bool {
	if o == nil || o.sender == nil {
		return false
	}
	q := o.queue(peer)
	if q == nil {
		return false
	}
	if class == ClassVideo {
		return o.SendVideo(peer, VideoT0, 0, kind, payload)
	}
	ch := q.control
	if class == ClassAudio {
		ch = q.audio
	}
	select {
	case ch <- outFrame{kind, payload}:
		return true
	default:
		o.dropped[class].Add(1)
		// A full queue means the link to this peer cannot keep up; for control it means signals
		// (joins, tree updates, NACKs) are lost, which is worth a warning on its own.
		o.lim.Log(o.log, slog.LevelWarn, "drop:"+className(class)+":"+peer.String(),
			"Outbox queue full, dropping frames", "peer", calllog.Peer(peer), "class", className(class),
			"dropped_total", o.dropped[class].Load())
		return false
	}
}

// Forget stops the worker of a peer that left the room.
func (o *Outbox) Forget(peer types.PeerID) {
	o.mu.Lock()
	q := o.peers[peer]
	delete(o.peers, peer)
	o.mu.Unlock()
	if q != nil {
		q.cancel()
		o.log.Debug("Outbox stopped sending to a peer that left", "peer", calllog.Peer(peer))
	}
}

func (o *Outbox) Close() {
	o.cancel()
	o.mu.Lock()
	o.peers = make(map[types.PeerID]*peerQueue)
	o.mu.Unlock()
}

func (o *Outbox) Stats() OutboxStats {
	var s OutboxStats
	for i := 0; i < 3; i++ {
		s.Sent[i], s.Dropped[i], s.Failed[i] = o.sent[i].Load(), o.dropped[i].Load(), o.failed[i].Load()
	}
	s.AgedT2, s.AgedT1, s.Flushes = o.agedT2.Load(), o.agedT1.Load(), o.flushes.Load()
	return s
}

// VideoBacklog is the deepest video queue across peers: a growing backlog means the path
// cannot carry what we send.
func (o *Outbox) VideoBacklog() int {
	if o == nil {
		return 0
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	deepest := 0
	for _, q := range o.peers {
		if n := q.video.len(); n > deepest {
			deepest = n
		}
	}
	return deepest
}

// VideoQueueLen is the capacity of each peer's video queue.
const VideoQueueLen = videoQueueLen

func (o *Outbox) queue(peer types.PeerID) *peerQueue {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ctx.Err() != nil {
		return nil
	}
	if q := o.peers[peer]; q != nil {
		return q
	}
	ctx, cancel := context.WithCancel(o.ctx)
	q := &peerQueue{
		control: make(chan outFrame, controlQueueLen),
		audio:   make(chan outFrame, audioQueueLen),
		video:   newVideoQueue(),
		cancel:  cancel,
	}
	o.peers[peer] = q
	go o.run(ctx, peer, q)
	return q
}

func (o *Outbox) run(ctx context.Context, peer types.PeerID, q *peerQueue) {
	for {
		// strict priority: drain control, then audio, before touching video
		select {
		case f := <-q.control:
			o.deliver(peer, ClassControl, f)
			continue
		default:
		}
		select {
		case f := <-q.audio:
			o.deliver(peer, ClassAudio, f)
			continue
		default:
		}
		if it, ok := o.nextVideo(peer, q); ok {
			o.deliver(peer, ClassVideo, it.outFrame)
			continue
		}
		select {
		case <-ctx.Done():
			return
		case f := <-q.control:
			o.deliver(peer, ClassControl, f)
		case f := <-q.audio:
			o.deliver(peer, ClassAudio, f)
		case <-q.video.wake:
		}
	}
}

// nextVideo takes the next video packet of a peer by the age rule, and counts what the rule cut.
func (o *Outbox) nextVideo(peer types.PeerID, q *peerQueue) (videoItem, bool) {
	now := time.Now()
	it, ok, t2, t1, flushed := q.video.take(now, o.ageLimit(peer))
	if t2 > 0 {
		o.agedT2.Add(uint64(t2))
		o.lim.Log(o.log, slog.LevelInfo, "aged-t2:"+peer.String(), "Outbox cut old T2 video",
			"peer", calllog.Peer(peer), "packets", t2, "aged_t2_total", o.agedT2.Load())
	}
	if t1 > 0 {
		o.agedT1.Add(uint64(t1))
		o.lim.Log(o.log, slog.LevelInfo, "aged-t1:"+peer.String(), "Outbox cut old T1 video",
			"peer", calllog.Peer(peer), "packets", t1, "aged_t1_total", o.agedT1.Load())
	}
	if flushed {
		o.flushes.Add(1)
		o.lim.Log(o.log, slog.LevelWarn, "flush:"+peer.String(), "Outbox flushed a peer's video: base layer too old",
			"peer", calllog.Peer(peer), "flushes_total", o.flushes.Load())
		if f := o.onFlush.Load(); f != nil && now.Sub(q.lastFlush) >= flushGap {
			q.lastFlush = now
			(*f)(peer)
		}
	}
	return it, ok
}

func (o *Outbox) deliver(peer types.PeerID, class TrafficClass, f outFrame) {
	var err error
	if class == ClassControl {
		err = o.sender.SendRawFrame(peer, f.kind, f.payload)
	} else {
		err = o.sender.SendUnreliableFrame(peer, f.kind, f.payload)
		if errors.Is(err, transport.ErrDatagramTooLarge) {
			// path MTU smaller than expected: keep the call alive over the reliable path
			err = o.sender.SendRawFrame(peer, f.kind, f.payload)
		}
	}
	if err != nil {
		o.failed[class].Add(1)
		o.lim.Log(o.log, slog.LevelWarn, "fail:"+className(class)+":"+peer.String(),
			"Failed to send call frame", "peer", calllog.Peer(peer), "class", className(class),
			"failed_total", o.failed[class].Load(), "err", err)
		return
	}
	o.sent[class].Add(1)
}

// VideoClass is the layer a video packet belongs to: the base layer (and keyframes), or an upper layer.
type VideoClass uint8

const (
	VideoT0 VideoClass = iota // base layer, keyframes and their parity
	VideoT1
	VideoT2
)

// SendVideo enqueues a video packet with its layer and the frame it belongs to (0: none) without
// blocking; it returns false if the packet was dropped.
func (o *Outbox) SendVideo(peer types.PeerID, vc VideoClass, frame uint64, kind transport.Kind, payload []byte) bool {
	if o == nil || o.sender == nil {
		return false
	}
	q := o.queue(peer)
	if q == nil {
		return false
	}
	ok, evicted := q.video.put(videoItem{outFrame: outFrame{kind, payload}, at: time.Now(), class: vc, frame: frame})
	if evicted {
		o.dropped[ClassVideo].Add(1) // an upper layer made way: still a drop, and pressure on the encoder
	}
	if ok {
		return true
	}
	o.dropped[ClassVideo].Add(1)
	o.lim.Log(o.log, slog.LevelWarn, "drop:video:"+peer.String(),
		"Outbox queue full, dropping frames", "peer", calllog.Peer(peer), "class", "video",
		"dropped_total", o.dropped[ClassVideo].Load())
	return false
}

// Age limits of queued video: the delay a viewer is made to wait at most before the upper layers of
// what is left are cut. A relayed path is slower, so it is given more.
const (
	AgeLimitDirect = 150 * time.Millisecond
	AgeLimitRelay  = 250 * time.Millisecond
	// flushGap is the least time between two keyframe requests after flushes of one peer.
	flushGap = time.Second
)

// SetAgeLimit sets the age limit per peer (nil: AgeLimitRelay for all, the safe one).
func (o *Outbox) SetAgeLimit(f func(types.PeerID) time.Duration) { o.limitFor.Store(&f) }

// AgeLimitFor is the age limit in force for a peer.
func (o *Outbox) AgeLimitFor(peer types.PeerID) time.Duration { return o.ageLimit(peer) }

// HasFlushHandler reports whether the call layer has set what a flush asks for.
func (o *Outbox) HasFlushHandler() bool { return o.onFlush.Load() != nil }

func (o *Outbox) ageLimit(peer types.PeerID) time.Duration {
	if f := o.limitFor.Load(); f != nil && *f != nil {
		return (*f)(peer)
	}
	return AgeLimitRelay
}

// SetFlushHandler sets what is called, at most once a second per peer, after a peer's video queue was
// flushed: the call layer asks its encoder for a keyframe.
func (o *Outbox) SetFlushHandler(f func(peer types.PeerID)) { o.onFlush.Store(&f) }

// VideoQueueDelayFor is the delay the send queue adds to the video of every one of peers: the least of the ages
// of their oldest packets (0 for a peer with nothing waiting, and for no peers). Our own uplink backs up the queues
// of all of them; one slow or relayed viewer's queue says nothing of the path to the others.
func (o *Outbox) VideoQueueDelayFor(peers []types.PeerID) time.Duration {
	if o == nil || len(peers) == 0 {
		return 0
	}
	now := time.Now()
	o.mu.Lock()
	defer o.mu.Unlock()
	least := time.Duration(-1)
	for _, p := range peers {
		var a time.Duration
		if q := o.peers[p]; q != nil {
			a = q.video.age(now)
		}
		if least < 0 || a < least {
			least = a
		}
	}
	return least
}

// VideoQueueDelay is the age of the oldest video packet waiting, across peers: the delay the send
// queue adds to video, in time instead of packets (a packet count says little: 1024 packets are 0.8 s
// at 12 Mbit/s and 16 s at 600 kbit/s).
func (o *Outbox) VideoQueueDelay() time.Duration {
	if o == nil {
		return 0
	}
	now := time.Now()
	o.mu.Lock()
	defer o.mu.Unlock()
	var oldest time.Duration
	for _, q := range o.peers {
		if a := q.video.age(now); a > oldest {
			oldest = a
		}
	}
	return oldest
}
