//go:build !android && !ios

package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/sdp/v3"
	"github.com/pion/webrtc/v4"
)

// Local capture roles fed by the UI. They map to the first four m-lines of the bridge offer,
// in this order, so the UI attaches tracks with replaceTrack and never renegotiates.
const (
	RoleMic    = "mic"
	RoleCamera = "camera"
	RoleScreen = "screen"
	// RoleScreenAudio is the sound of the shared screen; it goes out with the screen stream.
	RoleScreenAudio = "screenaudio"
	// RoleWhisper is the whisper branch of the microphone (vwhisper.md §7.3). It is the last line of the
	// offer, so every other line keeps its place, and its packets never reach the room.
	RoleWhisper = "whisper"
)

// WhisperLines is how many lines the whisper adds at the end of the offer: the one the UI sends the
// whisper branch on, and the playback track of an incoming whisper (slot "w0").
const WhisperLines = 2

// WhisperSupported: this build has the whisper line.
const WhisperSupported = true

// whisperFmtp is what the core asks the browser's Opus encoder for on the whisper line: 20 ms frames,
// constant bitrate, about 24 kbit/s, no DTX and no in-band FEC, so that every packet is about 60 bytes and
// none is longer than the 120 bytes of a whisper unit, and the rhythm of 20 ms holds in pauses (the
// encoder sends a frame of silence). The receiver of RFC 7587 parameters is the encoder's peer.
const whisperFmtp = "minptime=20;maxptime=20;cbr=1;maxaveragebitrate=24000;usedtx=0;useinbandfec=0;stereo=0;sprop-stereo=0"

const whisperPT webrtc.PayloadType = 118

func whisperCodec() webrtc.RTPCodecParameters {
	return webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: audioClock, Channels: 1, SDPFmtpLine: whisperFmtp},
		PayloadType:        whisperPT,
	}
}

var localRoles = []string{RoleMic, RoleCamera, RoleScreen, RoleScreenAudio}

func isAudioRole(role string) bool { return role == RoleMic || role == RoleScreenAudio }

const (
	// AudioSlots is how many remote speakers can be heard at once; each gets its own track so
	// the UI mixes, meters and sets volume per person.
	AudioSlots = 16
	// VideoSlots is how many remote streams can be watched at once.
	VideoSlots = 4
	// StreamAudioSlots carry the sound of watched streams, one per stream, apart from the voices
	// so the UI gives a stream its own volume and does not take it for somebody speaking.
	StreamAudioSlots = VideoSlots
	// PreviewSlots carry our own screen as viewers get it, when the app encodes it itself: the
	// webview has no capture of its own to preview then.
	PreviewSlots = 1
	// slotReuseIdle: a slot whose source has been silent this long may be handed to a new source.
	slotReuseIdle = 5 * time.Second

	audioClock = 48000
	videoClock = 90000
)

var ErrNoSlot = errors.New("all media slots are busy")

// The ICE timers of the link to the UI. It never leaves the computer, so a few seconds of silence
// already mean it is broken (a change of the computer's networks does that), and the sooner this is
// known the sooner it is restarted. A failed link can be restarted too (RestartOffer).
const (
	linkSilence   = 3 * time.Second
	linkGiveUp    = 25 * time.Second
	linkKeepalive = time.Second
)

// SlotEvent tells the UI which remote source a playback track carries.
type SlotEvent struct {
	Slot     string `json:"slot"`     // "a0".."a15" / "v0".."v3" / "s0".."s3" / "p0", also the MediaStream id suffix
	Kind     string `json:"kind"`     // "audio" | "video" | "streamaudio" | "preview"
	Peer     string `json:"peer"`     // broadcaster peer ID (hex)
	StreamID string `json:"streamId"` // stream ID for video and stream audio, "voice" for voices
	Active   bool   `json:"active"`
}

// LocalRTPHandler receives RTP packets captured by the UI, tagged with their role.
type LocalRTPHandler func(role string, payload []byte)

type slot struct {
	id     string
	kind   string
	clock  uint32
	track  *webrtc.TrackLocalStaticRTP
	sender *webrtc.RTPSender

	// the catch-up pulse (catchup.go): the id of the playout-delay extension on this line, 0 until a first pulse
	playoutID uint8
	pulsedAt  time.Time

	owner    string // audio: peer hex; video: stream ID
	peer     string
	lastUsed time.Time

	// RTP rewriting keeps one continuous sequence/timestamp space per playback track, so a
	// track handed to a new source looks like a pause, not a corrupt stream.
	started, rebase bool
	srcSSRC         uint32
	seqOffset       uint16
	tsOffset        uint32
	lastSeq         uint16
	lastTS          uint32
	lastWrite       time.Time
}

// LocalMediaBridge is the WebRTC loopback between the Wails UI (browser engine) and the Go core.
// It uses Pure Go Pion WebRTC without any CGO dependencies.
type LocalMediaBridge struct {
	catchUp bool // ECHOFOG_VIEW_CATCHUP, read when the link was made

	mu sync.Mutex

	peerConnection *webrtc.PeerConnection
	localSSRC      map[string]uint32 // role -> SSRC of the UI capture track
	audio, video   []*slot
	streamAudio    []*slot
	preview        []*slot
	whisper        *slot
	whisperRecv    *webrtc.RTPTransceiver
	firstOffer     string     // the offer the page was set up with
	restart        sync.Mutex // one restart of the link at a time

	units, droppedUnits, restarts atomic.Uint64 // Counters

	onLocalRTP        RTPPacketHandlerCompat
	onSlot            func(SlotEvent)
	onKeyframe        func(streamID string)
	onPreviewKeyframe func(streamID string)
	ctx               context.Context
	cancel            context.CancelFunc
	now               func() time.Time

	// The bridge runs per RTP packet; write and parse failures go through lim.
	log *slog.Logger
	lim *calllog.Limiter
}

// RTPPacketHandlerCompat is the callback signature used by the call manager.
type RTPPacketHandlerCompat = LocalRTPHandler

// Options wires the bridge into the call manager.
type Options struct {
	OnLocalRTP LocalRTPHandler
	// OnSlot reports slot assignments; the UI uses it to label tracks with people.
	OnSlot func(SlotEvent)
	// OnKeyframeNeeded fires when the UI decoder of a watched stream sends PLI/FIR.
	OnKeyframeNeeded func(streamID string)
	// OnPreviewKeyframeNeeded fires when the UI decoder of our own preview does.
	OnPreviewKeyframeNeeded func(streamID string)
	// OnState reports that the link to the UI was lost (false) or is up (true).
	OnState func(up bool)

	// settings lets a test put the bridge on a network of its own.
	settings func(*webrtc.SettingEngine)
}

// NewLocalMediaBridge creates and configures the local WebRTC bridge instance.
func NewLocalMediaBridge(opts Options) (*LocalMediaBridge, error) {
	ctx, cancel := context.WithCancel(context.Background())

	mediaEngine := &webrtc.MediaEngine{}
	if err := mediaEngine.RegisterDefaultCodecs(); err != nil {
		cancel()
		return nil, fmt.Errorf("register default codecs: %w", err)
	}
	if err := mediaEngine.RegisterCodec(whisperCodec(), webrtc.RTPCodecTypeAudio); err != nil {
		cancel()
		return nil, fmt.Errorf("register whisper codec: %w", err)
	}
	// MID lets Pion route UI tracks attached later with replaceTrack, before their SSRC is known.
	for _, kind := range []webrtc.RTPCodecType{webrtc.RTPCodecTypeAudio, webrtc.RTPCodecTypeVideo} {
		if err := mediaEngine.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: sdp.SDESMidURI}, kind); err != nil {
			cancel()
			return nil, err
		}
	}

	catchUp := catchUpWanted()
	if catchUp {
		if err := registerPlayoutDelay(mediaEngine); err != nil {
			cancel()
			return nil, err
		}
	}

	// Without receiver reports and transport-cc feedback the browser's bandwidth estimate never
	// leaves its low start value and the encoder smears every moving frame. The real network cap
	// comes separately, as REMB from SetSendBitrate.
	registry := &interceptor.Registry{}
	if err := webrtc.ConfigureRTCPReports(registry); err != nil {
		cancel()
		return nil, err
	}
	if err := webrtc.ConfigureTWCCSender(mediaEngine, registry); err != nil {
		cancel()
		return nil, err
	}

	settings := webrtc.SettingEngine{}
	settings.SetICETimeouts(linkSilence, linkGiveUp, linkKeepalive)
	if opts.settings != nil {
		opts.settings(&settings)
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(mediaEngine), webrtc.WithInterceptorRegistry(registry),
		webrtc.WithSettingEngine(settings))
	pc, err := api.NewPeerConnection(webrtc.Configuration{ICEServers: []webrtc.ICEServer{}})
	if err != nil {
		cancel()
		return nil, fmt.Errorf("new peer connection: %w", err)
	}

	b := &LocalMediaBridge{
		peerConnection:    pc,
		localSSRC:         make(map[string]uint32),
		onLocalRTP:        opts.OnLocalRTP,
		onSlot:            opts.OnSlot,
		onKeyframe:        opts.OnKeyframeNeeded,
		onPreviewKeyframe: opts.OnPreviewKeyframeNeeded,
		ctx:               ctx,
		cancel:            cancel,
		now:               time.Now,
		log:               slog.Default().With("component", "call-bridge"),
		lim:               calllog.New(calllog.Every),
		catchUp:           catchUp,
	}
	fail := func(err error) (*LocalMediaBridge, error) {
		cancel()
		_ = pc.Close()
		return nil, err
	}

	// m-lines 0..3: what the UI captures (mic, camera, screen, screen audio).
	h264 := h264Codecs(mediaEngine)
	for _, role := range localRoles {
		kind := webrtc.RTPCodecTypeVideo
		if isAudioRole(role) {
			kind = webrtc.RTPCodecTypeAudio
		}
		t, err := pc.AddTransceiverFromKind(kind, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
		if err != nil {
			return fail(err)
		}
		if kind == webrtc.RTPCodecTypeVideo && len(h264) > 0 {
			// relays never transcode, so every broadcaster must send what every viewer decodes
			if err := t.SetCodecPreferences(h264); err != nil {
				return fail(err)
			}
		}
	}

	// Then the playback pool: one track per remote speaker / watched stream.
	for i := 0; i < AudioSlots; i++ {
		s, err := b.addSlot(fmt.Sprintf("a%d", i), "audio", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: audioClock, Channels: 2}, audioClock)
		if err != nil {
			return fail(err)
		}
		b.audio = append(b.audio, s)
	}
	for i := 0; i < VideoSlots; i++ {
		s, err := b.addSlot(fmt.Sprintf("v%d", i), "video", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: videoClock}, videoClock)
		if err != nil {
			return fail(err)
		}
		b.video = append(b.video, s)
	}
	// Last, so the voice and video slots keep their places: the sound of watched streams.
	for i := 0; i < StreamAudioSlots; i++ {
		s, err := b.addSlot(fmt.Sprintf("s%d", i), "streamaudio", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: audioClock, Channels: 2}, audioClock)
		if err != nil {
			return fail(err)
		}
		b.streamAudio = append(b.streamAudio, s)
	}
	for i := 0; i < PreviewSlots; i++ {
		s, err := b.addSlot(fmt.Sprintf("p%d", i), "preview", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: videoClock}, videoClock)
		if err != nil {
			return fail(err)
		}
		b.preview = append(b.preview, s)
	}

	// Last of all, so that no other line moves: the whisper (vwhisper.md §7.3). The line the UI sends
	// the whisper branch on, with the Opus parameters of whisperFmtp, and the track an incoming whisper
	// is played on, which the UI plays in the same audio graph as the voices of the room.
	wt, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
	if err != nil {
		return fail(err)
	}
	if err := wt.SetCodecPreferences([]webrtc.RTPCodecParameters{whisperCodec()}); err != nil {
		return fail(err)
	}
	b.whisperRecv = wt
	// The track an incoming whisper is played on. It is declared as the browser's own Opus: a
	// browser ignores the whisper parameters of the line above and always answers Opus as two
	// channels, so a track declared mono with whisperFmtp could not be bound to that answer at all
	// (pion: "codec is not supported by remote") and the whole loopback failed to come up.
	ws, err := b.addSlot("w0", "whisper", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: audioClock, Channels: 2}, audioClock)
	if err != nil {
		return fail(err)
	}
	b.whisper = ws

	// The loopback to the UI never crosses a network, so a failed or disconnected state means the
	// webview side went away or broke: from then on the user hears and sees nothing.
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		switch st {
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateDisconnected:
			b.log.Warn("Media bridge to the UI lost", "state", st.String())
			if opts.OnState != nil && b.ctx.Err() == nil {
				opts.OnState(false)
			}
		case webrtc.PeerConnectionStateConnected:
			b.log.Info("Media bridge to the UI connected", b.linkAttrs()...)
			if opts.OnState != nil && b.ctx.Err() == nil {
				opts.OnState(true)
			}
		default:
			b.log.Debug("Media bridge state changed", "state", st.String())
		}
	})
	pc.OnICEConnectionStateChange(func(st webrtc.ICEConnectionState) {
		if st == webrtc.ICEConnectionStateFailed {
			b.log.Warn("Media bridge ICE failed")
			return
		}
		b.log.Debug("Media bridge ICE state changed", "state", st.String())
	})
	pc.OnSignalingStateChange(func(st webrtc.SignalingState) {
		b.log.Debug("Media bridge signaling state changed", "state", st.String())
	})

	pc.OnTrack(func(track *webrtc.TrackRemote, receiver *webrtc.RTPReceiver) {
		role := b.roleOf(receiver)
		if role == "" {
			b.log.Warn("Ignored UI track on an unexpected transceiver", "kind", track.Kind().String(), "codec", track.Codec().MimeType)
			return
		}
		b.log.Info("UI capture track started", "role", role, "codec", track.Codec().MimeType, "ssrc", uint32(track.SSRC()))
		b.mu.Lock()
		b.localSSRC[role] = uint32(track.SSRC())
		b.mu.Unlock()
		go b.readIncomingTrack(role, track)
	})

	return b, nil
}

// linkAttrs says what the link to the UI runs over, for the log: the kinds of the two addresses and
// the name of this side's network interface, never an address. A change of that interface is what
// breaks the link, so a report should name it.
func (b *LocalMediaBridge) linkAttrs() []any {
	receivers := b.peerConnection.GetReceivers()
	if len(receivers) == 0 || receivers[0].Transport() == nil {
		return nil
	}
	pair, err := receivers[0].Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || pair == nil || pair.Local == nil || pair.Remote == nil {
		return nil
	}
	return []any{"local", pair.Local.Typ.String(), "remote", pair.Remote.Typ.String(),
		"interface", interfaceName(pair.Local.Address)}
}

// interfaceName is the name of the interface that holds the address, "" when none does.
func interfaceName(address string) string {
	want := net.ParseIP(address)
	ifaces, err := net.Interfaces()
	if want == nil || err != nil {
		return ""
	}
	for _, i := range ifaces {
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(want) {
				return i.Name
			}
		}
	}
	return ""
}

// h264Codecs mirrors the packetization-mode=1 H264 entries of Pion's RegisterDefaultCodecs
// (same payload types), High profile first. Mode 0 cannot carry the large NAL units of 4K frames.
func h264Codecs(_ *webrtc.MediaEngine) []webrtc.RTPCodecParameters {
	fb := []webrtc.RTCPFeedback{{Type: "goog-remb"}, {Type: webrtc.TypeRTCPFBTransportCC}, {Type: "ccm", Parameter: "fir"}, {Type: "nack"}, {Type: "nack", Parameter: "pli"}}
	mk := func(pt webrtc.PayloadType, profile string) webrtc.RTPCodecParameters {
		return webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType: webrtc.MimeTypeH264, ClockRate: videoClock,
				SDPFmtpLine:  "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=" + profile,
				RTCPFeedback: fb,
			},
			PayloadType: pt,
		}
	}
	return []webrtc.RTPCodecParameters{mk(112, "64001f"), mk(106, "42e01f"), mk(102, "42001f"), mk(127, "4d001f")}
}

func (b *LocalMediaBridge) addSlot(id, kind string, capability webrtc.RTPCodecCapability, clock uint32) (*slot, error) {
	track, err := webrtc.NewTrackLocalStaticRTP(capability, id, "efslot-"+id)
	if err != nil {
		return nil, err
	}
	t, err := b.peerConnection.AddTransceiverFromTrack(track, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
	if err != nil {
		return nil, err
	}
	s := &slot{id: id, kind: kind, clock: clock, track: track, sender: t.Sender()}
	go b.readSlotRTCP(s, t.Sender())
	return s, nil
}

// roleOf maps an incoming UI track to its capture role through the transceiver order.
func (b *LocalMediaBridge) roleOf(receiver *webrtc.RTPReceiver) string {
	if b.whisperRecv != nil && b.whisperRecv.Receiver() == receiver {
		return RoleWhisper
	}
	for i, t := range b.peerConnection.GetTransceivers() {
		if i >= len(localRoles) {
			break
		}
		if t.Receiver() == receiver {
			return localRoles[i]
		}
	}
	return ""
}

// readIncomingTrack forwards RTP packets from local UI microphone/camera/screen into Go core.
func (b *LocalMediaBridge) readIncomingTrack(role string, track *webrtc.TrackRemote) {
	for {
		select {
		case <-b.ctx.Done():
			return
		default:
		}
		pkt, _, err := track.ReadRTP()
		if err != nil {
			if b.ctx.Err() == nil {
				// the UI stopped this capture (mic muted, screen share ended) or the bridge broke
				if errors.Is(err, io.EOF) {
					b.log.Info("UI capture track ended", "role", role)
				} else {
					b.log.Warn("UI capture track read failed", "role", role, "err", err)
				}
			}
			return
		}
		if b.onLocalRTP == nil {
			continue
		}
		raw, err := pkt.Marshal()
		if err != nil {
			b.lim.Log(b.log, slog.LevelWarn, "marshal:"+role, "Dropped UI capture packet that could not be re-encoded", "role", role, "err", err)
			continue
		}
		b.onLocalRTP(role, raw)
	}
}

// readSlotRTCP drains sender feedback and turns the UI decoder's keyframe requests into
// network keyframe requests for the stream on that slot.
func (b *LocalMediaBridge) readSlotRTCP(s *slot, sender *webrtc.RTPSender) {
	for {
		pkts, _, err := sender.ReadRTCP()
		if err != nil {
			if b.ctx.Err() == nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe) {
				b.log.Debug("Playback slot feedback ended", "slot", s.id, "err", err)
			}
			return
		}
		ask := b.onKeyframe
		if s.kind == "preview" {
			ask = b.onPreviewKeyframe
		}
		if (s.kind != "video" && s.kind != "preview") || ask == nil {
			continue
		}
		for _, p := range pkts {
			switch p.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				b.mu.Lock()
				owner := s.owner
				b.mu.Unlock()
				if owner != "" {
					b.lim.Log(b.log, slog.LevelDebug, "pli:"+s.id, "UI decoder asked for a keyframe", "slot", s.id, "stream", owner)
					ask(owner)
				}
			}
		}
	}
}

// PushRemoteAudio plays a remote voice unit (a full RTP packet) on its speaker's own track.
func (b *LocalMediaBridge) PushRemoteAudio(pkt *media.MediaPacket) error {
	peer := pkt.Broadcaster.String()
	return b.push(b.audio, peer, peer, "voice", pkt.Payload)
}

// PushRemoteStreamAudio plays the sound of a watched stream (a full RTP packet) on its own track.
func (b *LocalMediaBridge) PushRemoteStreamAudio(pkt *media.MediaPacket) error {
	return b.push(b.streamAudio, pkt.StreamID, pkt.Broadcaster.String(), pkt.StreamID, pkt.Payload)
}

// PushLocalPreview plays an RTP packet of our own stream on the preview track, so the UI shows
// what viewers get.
func (b *LocalMediaBridge) PushLocalPreview(streamID string, packet []byte) error {
	return b.push(b.preview, streamID, "", streamID, packet)
}

// ReleasePreview frees the preview track of a stream we stopped.
func (b *LocalMediaBridge) ReleasePreview(streamID string) { b.release(b.preview, streamID, streamID) }

// PushRemoteVideo plays a remote stream unit (a full RTP packet) on that stream's own track.
func (b *LocalMediaBridge) PushRemoteVideo(pkt *media.MediaPacket) error {
	return b.push(b.video, pkt.StreamID, pkt.Broadcaster.String(), pkt.StreamID, pkt.Payload)
}

func (b *LocalMediaBridge) push(pool []*slot, owner, peer, streamID string, unit []byte) (err error) {
	b.units.Add(1)
	defer func() {
		if err != nil {
			b.droppedUnits.Add(1)
		}
	}()
	var p rtp.Packet
	if err := p.Unmarshal(unit); err != nil {
		err = fmt.Errorf("remote unit is not an RTP packet: %w", err)
		b.lim.Log(b.log, slog.LevelWarn, "unmarshal:"+owner, "Dropped remote media unit that is not RTP",
			"stream", streamID, "peer", shortHex(peer), "err", err)
		return err
	}
	now := b.now()

	b.mu.Lock()
	s, ev, prev := b.slotForLocked(pool, owner, peer, streamID, now)
	if s == nil {
		b.mu.Unlock()
		// every slot of the pool carries a source that is still playing: this one is not heard or seen
		b.lim.Log(b.log, slog.LevelWarn, "noslot:"+owner, "No free playback slot, remote media not played",
			"stream", streamID, "peer", shortHex(peer), "slots", len(pool))
		return ErrNoSlot
	}
	s.rewrite(&p, now)
	s.playout(&p, now)
	track := s.track
	b.mu.Unlock()

	if ev != nil {
		if prev != "" {
			b.log.Info("Playback slot taken over from an idle source", "slot", ev.Slot, "kind", ev.Kind, "peer", shortHex(peer), "stream", streamID, "previous", shortHex(prev))
		} else {
			b.log.Info("Playback slot assigned", "slot", ev.Slot, "kind", ev.Kind, "peer", shortHex(peer), "stream", streamID)
		}
		if b.onSlot != nil {
			b.onSlot(*ev)
		}
	}
	if err := track.WriteRTP(&p); err != nil {
		b.lim.Log(b.log, slog.LevelWarn, "write:"+s.id, "Failed to write remote media to the UI track",
			"slot", s.id, "stream", streamID, "peer", shortHex(peer), "err", err)
		return err
	}
	return nil
}

// shortHex shortens a hex peer ID (or a stream ID) the way calllog.Peer does.
func shortHex(peer string) string {
	if len(peer) > 12 {
		return peer[:12]
	}
	return peer
}

// slotForLocked returns the slot of owner, assigning a free or long-idle one if needed.
// prev is the owner an idle slot was taken from, if any.
func (b *LocalMediaBridge) slotForLocked(pool []*slot, owner, peer, streamID string, now time.Time) (*slot, *SlotEvent, string) {
	var free, idle *slot
	for _, s := range pool {
		if s.owner == owner {
			s.lastUsed = now
			return s, nil, ""
		}
		if s.owner == "" && free == nil {
			free = s
		}
		if s.owner != "" && now.Sub(s.lastUsed) >= slotReuseIdle && (idle == nil || s.lastUsed.Before(idle.lastUsed)) {
			idle = s
		}
	}
	s := free
	if s == nil {
		s = idle
	}
	if s == nil {
		return nil, nil, ""
	}
	prev := s.owner
	s.owner, s.peer, s.lastUsed, s.rebase = owner, peer, now, true
	return s, &SlotEvent{Slot: s.id, Kind: s.kind, Peer: peer, StreamID: streamID, Active: true}, prev
}

// rewrite maps the source's RTP numbering onto the slot's continuous numbering and drops header
// extensions: their IDs were negotiated by the broadcaster's session, not ours.
func (s *slot) rewrite(p *rtp.Packet, now time.Time) {
	p.Header.Extension = false
	p.Header.Extensions = nil
	p.Header.ExtensionProfile = 0

	if s.rebase || !s.started || p.SSRC != s.srcSSRC {
		if s.started {
			s.seqOffset = s.lastSeq + 1 - p.SequenceNumber
			gap := uint32(now.Sub(s.lastWrite).Seconds()*float64(s.clock)) + 1
			s.tsOffset = s.lastTS + gap - p.Timestamp
		}
		s.started, s.rebase, s.srcSSRC = true, false, p.SSRC
	}
	p.SequenceNumber += s.seqOffset
	p.Timestamp += s.tsOffset
	if int16(p.SequenceNumber-s.lastSeq) > 0 || s.lastWrite.IsZero() {
		s.lastSeq = p.SequenceNumber
	}
	if int32(p.Timestamp-s.lastTS) > 0 || s.lastWrite.IsZero() {
		s.lastTS = p.Timestamp
	}
	s.lastWrite = now
}

// Rebase makes the slots of a stream take the next packet as a new start: the sequence numbers and
// timestamps go on from where they were. It is how a replay from the buffer takes the place of the
// live stream on the same tracks, and the live stream takes it back.
func (b *LocalMediaBridge) Rebase(streamID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, pool := range [][]*slot{b.video, b.streamAudio} {
		for _, s := range pool {
			if s.owner == streamID {
				s.rebase = true
			}
		}
	}
}

// ReleaseVideo frees the slot of a stream that is no longer watched.
func (b *LocalMediaBridge) ReleaseVideo(streamID string) {
	b.release(b.video, streamID, streamID)
	b.release(b.streamAudio, streamID, streamID)
}

// ReleaseAudio frees the slot of a member that left.
func (b *LocalMediaBridge) ReleaseAudio(peer string) { b.release(b.audio, peer, "voice") }

func (b *LocalMediaBridge) release(pool []*slot, owner, streamID string) {
	b.mu.Lock()
	var ev *SlotEvent
	for _, s := range pool {
		if s.owner == owner {
			ev = &SlotEvent{Slot: s.id, Kind: s.kind, Peer: s.peer, StreamID: streamID}
			s.owner, s.peer = "", ""
		}
	}
	b.mu.Unlock()
	if ev != nil {
		b.log.Info("Playback slot released", "slot", ev.Slot, "kind", ev.Kind, "peer", shortHex(ev.Peer), "stream", streamID)
		if b.onSlot != nil {
			b.onSlot(*ev)
		}
	}
}

// Slots lists active assignments, so a reloaded UI can relabel its tracks.
func (b *LocalMediaBridge) Slots() []SlotEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []SlotEvent
	for _, pool := range [][]*slot{b.audio, b.video, b.streamAudio, b.preview} {
		for _, s := range pool {
			if s.owner == "" {
				continue
			}
			sid := "voice"
			if s.kind != "audio" {
				sid = s.owner
			}
			out = append(out, SlotEvent{Slot: s.id, Kind: s.kind, Peer: s.peer, StreamID: sid, Active: true})
		}
	}
	return out
}

// RequestKeyframe asks the UI encoder of a capture role for an IDR frame via RTCP PLI, so new or
// recovering viewers do not wait for the next periodic keyframe.
func (b *LocalMediaBridge) RequestKeyframe(role string) error {
	b.mu.Lock()
	pc, ssrc := b.peerConnection, b.localSSRC[role]
	b.mu.Unlock()
	if pc == nil || ssrc == 0 {
		err := errors.New("no local video track to refresh")
		b.lim.Log(b.log, slog.LevelWarn, "pli-out:"+role, "Cannot ask the UI encoder for a keyframe", "role", role, "err", err)
		return err
	}
	if err := pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: ssrc}}); err != nil {
		b.lim.Log(b.log, slog.LevelWarn, "pli-out:"+role, "Failed to ask the UI encoder for a keyframe", "role", role, "err", err)
		return err
	}
	return nil
}

// SetSendBitrate caps the UI encoder of a capture role with an RTCP REMB, so it lowers its rate
// when the network path backs up instead of the path dropping packets at random.
func (b *LocalMediaBridge) SetSendBitrate(role string, bps uint64) error {
	b.mu.Lock()
	pc, ssrc := b.peerConnection, b.localSSRC[role]
	b.mu.Unlock()
	if pc == nil || ssrc == 0 {
		// normal for a moment after a stream starts, before the UI attaches its track
		err := errors.New("no local video track to limit")
		b.lim.Log(b.log, slog.LevelDebug, "remb:"+role, "Cannot cap the UI encoder yet", "role", role, "err", err)
		return err
	}
	if err := pc.WriteRTCP([]rtcp.Packet{&rtcp.ReceiverEstimatedMaximumBitrate{Bitrate: float32(bps), SSRCs: []uint32{ssrc}}}); err != nil {
		b.lim.Log(b.log, slog.LevelWarn, "remb:"+role, "Failed to cap the UI encoder bitrate", "role", role, "kbps", bps/1000, "err", err)
		return err
	}
	return nil
}

// CreateOffer generates a WebRTC SDP Offer for Wails frontend.
func (b *LocalMediaBridge) CreateOffer() (string, error) {
	sdp, err := b.offer(nil)
	if err == nil {
		b.mu.Lock()
		b.firstOffer = sdp
		b.mu.Unlock()
	}
	return sdp, err
}

// RestartOffer makes a new offer that restarts the link to the UI on the same connection (an ICE
// restart): the tracks, the lines and the encryption stay, new addresses and a new path are chosen.
// It works on a link that is disconnected or failed; the UI answers it like the first offer.
func (b *LocalMediaBridge) RestartOffer() (string, error) {
	b.restart.Lock()
	defer b.restart.Unlock()
	b.restarts.Add(1)
	b.log.Info("Stream event", "event", "bridge-restart")
	// The page does not take our one-channel whisper form as it is: Chromium rejects the line,
	// Pion's own peer answers it with two-channel Opus. With the line limited to that form Pion then
	// leaves it out of every later offer and gives up ("excessive retries"). So Pion writes the
	// offer without the limit, and the page gets the line as the first offer had it, with the new ICE
	// credentials.
	// (The limit cannot be put back: after the answer Pion no longer knows the one-channel form.)
	again, err := b.pendingOffer()
	if err != nil {
		return "", err
	}
	if again == "" {
		if err := b.whisperRecv.SetCodecPreferences(nil); err != nil {
			return "", err
		}
		if again, err = b.offer(&webrtc.OfferOptions{ICERestart: true}); err != nil {
			return "", err
		}
	}
	b.mu.Lock()
	first := b.firstOffer
	b.mu.Unlock()
	return keepSection(again, first, b.whisperRecv.Mid())
}

// pendingOffer is the offer that still waits for its answer, "" when none does. The UI lost it, or
// its answer: Pion makes no new offer over it, so the same one is given again.
func (b *LocalMediaBridge) pendingOffer() (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctx.Err() != nil {
		return "", errors.New("the media bridge is closed")
	}
	if b.peerConnection.SignalingState() != webrtc.SignalingStateHaveLocalOffer {
		return "", nil
	}
	d := b.peerConnection.LocalDescription()
	if d == nil {
		return "", nil
	}
	return d.SDP, nil
}

// keepSection returns offer with the media section of mid taken from first. The ICE credentials and
// candidates of that section stay those of offer.
func keepSection(offer, first, mid string) (string, error) {
	newHead, newSections := splitSDP(offer)
	_, oldSections := splitSDP(first)
	want := "a=mid:" + mid + "\r\n"
	old := ""
	for _, s := range oldSections {
		if strings.Contains(s, want) {
			old = s
		}
	}
	if old == "" {
		return "", errors.New("the first offer has no line with mid " + mid)
	}
	for i, s := range newSections {
		if !strings.Contains(s, want) {
			continue
		}
		var kept []string
		for _, line := range strings.SplitAfter(old, "\r\n") {
			if !isICELine(line) {
				kept = append(kept, line)
			}
		}
		for _, line := range strings.SplitAfter(s, "\r\n") {
			if isICELine(line) {
				kept = append(kept, line)
			}
		}
		newSections[i] = strings.Join(kept, "")
		return newHead + strings.Join(newSections, ""), nil
	}
	return "", errors.New("the new offer has no line with mid " + mid)
}

// splitSDP cuts an SDP into the session part and its media sections.
func splitSDP(s string) (head string, sections []string) {
	for i, part := range strings.Split(s, "\r\nm=") {
		if i == 0 {
			head = part + "\r\n"
			continue
		}
		part = "m=" + part
		if !strings.HasSuffix(part, "\r\n") {
			part += "\r\n"
		}
		sections = append(sections, part)
	}
	return head, sections
}

func isICELine(line string) bool {
	return strings.HasPrefix(line, "a=ice-") || strings.HasPrefix(line, "a=candidate:") ||
		strings.HasPrefix(line, "a=end-of-candidates")
}

func (b *LocalMediaBridge) offer(options *webrtc.OfferOptions) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctx.Err() != nil {
		return "", errors.New("the media bridge is closed")
	}

	offer, err := b.peerConnection.CreateOffer(options)
	if err != nil {
		b.log.Warn("Failed to create media bridge offer", "err", err)
		return "", err
	}
	gathered := webrtc.GatheringCompletePromise(b.peerConnection)
	if err := b.peerConnection.SetLocalDescription(offer); err != nil {
		b.log.Warn("Failed to set media bridge offer", "err", err)
		return "", err
	}
	// The UI gets one SDP and no trickle channel, so it must already carry our candidates.
	select {
	case <-gathered:
	case <-time.After(2 * time.Second):
		b.log.Warn("Media bridge ICE gathering did not finish in time, the offer may lack candidates")
	}
	b.log.Info("Media bridge offer created")
	return b.peerConnection.LocalDescription().SDP, nil
}

// SetRemoteAnswer sets the WebRTC SDP Answer received from Wails frontend.
func (b *LocalMediaBridge) SetRemoteAnswer(sdpAnswer string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.peerConnection.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdpAnswer}); err != nil {
		b.log.Warn("Rejected media bridge answer from the UI", "err", err)
		return err
	}
	b.log.Info("Media bridge answer applied")
	return nil
}

// Close gracefully closes the WebRTC loopback connection.
func (b *LocalMediaBridge) Close() error {
	b.cancel()
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.peerConnection != nil {
		if err := b.peerConnection.Close(); err != nil {
			b.log.Warn("Failed to close media bridge", "err", err)
			return err
		}
	}
	b.log.Debug("Media bridge closed")
	return nil
}

// WriteWhisper plays one Opus frame of an incoming whisper on the whisper track. seq is the unit's
// sequence number: it gives the RTP numbering, which the slot's rewrite keeps continuous.
func (b *LocalMediaBridge) WriteWhisper(opus []byte, seq uint32) error {
	p := rtp.Packet{
		Header:  rtp.Header{Version: 2, PayloadType: uint8(whisperPT), SequenceNumber: uint16(seq), Timestamp: seq * 960, SSRC: 0x57485350},
		Payload: append([]byte(nil), opus...),
	}
	b.mu.Lock()
	s := b.whisper
	if s == nil {
		b.mu.Unlock()
		return errors.New("the bridge has no whisper line")
	}
	s.rewrite(&p, b.now())
	track := s.track
	b.mu.Unlock()
	return track.WriteRTP(&p)
}

// Counters is what went into the bridge.
func (b *LocalMediaBridge) Counters() Counters {
	return Counters{Units: b.units.Load(), Dropped: b.droppedUnits.Load(), Restarts: b.restarts.Load()}
}
