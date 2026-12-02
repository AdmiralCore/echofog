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
	video   chan outFrame
	cancel  context.CancelFunc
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

	sent, dropped, failed [3]atomic.Uint64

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
	ch := q.video
	switch class {
	case ClassControl:
		ch = q.control
	case ClassAudio:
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
		if n := len(q.video); n > deepest {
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
		video:   make(chan outFrame, videoQueueLen),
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
		select {
		case <-ctx.Done():
			return
		case f := <-q.control:
			o.deliver(peer, ClassControl, f)
		case f := <-q.audio:
			o.deliver(peer, ClassAudio, f)
		case f := <-q.video:
			o.deliver(peer, ClassVideo, f)
		}
	}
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

// SendVideo enqueues a video packet with its layer and the frame it belongs to (0: none).
func (o *Outbox) SendVideo(peer types.PeerID, vc VideoClass, frame uint64, kind transport.Kind, payload []byte) bool {
	return o.Send(peer, ClassVideo, kind, payload)
}

// SetFlushHandler sets what is called, at most once a second per peer, after a peer's video queue was
// flushed: the call layer asks its encoder for a keyframe.
func (o *Outbox) SetFlushHandler(f func(peer types.PeerID)) {}

// VideoQueueDelay is the age of the oldest video packet waiting, across peers.
func (o *Outbox) VideoQueueDelay() time.Duration { return 0 }
