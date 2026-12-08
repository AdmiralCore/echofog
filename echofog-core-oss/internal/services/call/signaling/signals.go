package signaling

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
)

type SignalAction string

const (
	// Flooded over the voice tree, originated by the coordinator.
	ActionTreeManifest         SignalAction = "tree_manifest"
	ActionCoordinatorHeartbeat SignalAction = "coordinator_heartbeat"
	ActionStreamAnnounce       SignalAction = "stream_announce"
	ActionStreamClose          SignalAction = "stream_close"
	ActionStreamTreeUpdate     SignalAction = "stream_tree_update"
	// Flooded, originated by the peer the payload is about.
	ActionCoordinatorElection SignalAction = "coordinator_election"
	ActionVADState            SignalAction = "vad_state"

	// Unicast member -> coordinator.
	ActionJoin             SignalAction = "join"
	ActionLeave            SignalAction = "leave"
	ActionMemberHeartbeat  SignalAction = "member_heartbeat"
	ActionParentLost       SignalAction = "parent_lost"
	ActionStreamRegister   SignalAction = "stream_register"
	ActionStreamUnregister SignalAction = "stream_unregister"
	ActionStreamSubscribe  SignalAction = "stream_subscribe"
	ActionStreamUnsub      SignalAction = "stream_unsubscribe"
	ActionPing             SignalAction = "ping"
	ActionSyncRequest      SignalAction = "sync_request"
	ActionStreamReparent   SignalAction = "stream_reparent"
	ActionReport           SignalAction = "report"

	// Unicast between neighbours.
	ActionPong            SignalAction = "pong"
	ActionRoomSync        SignalAction = "room_sync"
	ActionAdopt           SignalAction = "adopt"
	ActionKeyframeRequest SignalAction = "keyframe_request"
	ActionKicked          SignalAction = "kicked"
	ActionNack            SignalAction = "nack"
	// ActionStreamFeedback is a viewer's report on its path for a stream, to its parent on the
	// stream's tree; a relay sends its subtree's on with its own. Older nodes reject it as unknown.
	ActionStreamFeedback SignalAction = "stream_feedback"
	// ActionStreamWeak names, from a stream's broadcaster to the coordinator, the viewers whose
	// path cannot carry the stream, to place at the bottom of its tree.
	ActionStreamWeak SignalAction = "stream_weak"
	// ActionMediaKey is the coordinator handing one member the call's new media key after the
	// members changed, sealed to the key exchange key that member's join carried (MediaKeyPayload).
	// Older nodes reject it as unknown; they keep the room key, which the coordinator then returns
	// everybody to.
	ActionMediaKey SignalAction = "media_key"
	// ActionMediaKeyAck is a member confirming it took the key of KeyAckPayload.Epoch. The
	// coordinator keeps sending with the previous key until every member has confirmed the new
	// one; a key handed out once may be lost on a link that had just come back.
	ActionMediaKeyAck SignalAction = "media_key_ack"

	// ActionDoorAsk is a knocker asking the coordinator of a call with a door for a challenge, and
	// ActionDoorChallenge the coordinator's answer (services.md 9.4.5). Neither is member-only.
	ActionDoorAsk       SignalAction = "door_ask"
	ActionDoorChallenge SignalAction = "door_challenge"
	// ActionDoorManifest floods the door's part of the manifest of a call with a door.
	ActionDoorManifest SignalAction = "door_manifest"

	// ActionRefInvalidate is a child telling its parent on a stream's tree that pictures were lost for
	// good, so that the broadcaster codes the next one without them (RefInvalidatePayload,
	// services.md 9.1). Older nodes reject it as unknown.
	ActionRefInvalidate SignalAction = "ref_invalidate"
)

// Kept for source compatibility with older callers.
const ActionStreamUnsubscribe = ActionStreamUnsub

var (
	ErrBadSignature  = errors.New("call signal signature is invalid")
	ErrSenderMissing = errors.New("call signal is not signed by its sender")
)

// IsFlooded reports whether an action travels room-wide over the voice tree.
func IsFlooded(a SignalAction) bool {
	switch a {
	case ActionTreeManifest, ActionCoordinatorHeartbeat, ActionStreamAnnounce, ActionStreamClose,
		ActionStreamTreeUpdate, ActionCoordinatorElection, ActionVADState, ActionDoorManifest:
		return true
	}
	return false
}

// CallSignalEnvelope wraps any signaling payload. Flooded envelopes are relayed byte-for-byte,
// so the signature lets every hop check who really originated them.
type CallSignalEnvelope struct {
	Action       SignalAction        `json:"action"`
	CallID       string              `json:"call_id"`
	Sender       types.PeerID        `json:"sender"`
	SenderPubKey types.PeerPublicKey `json:"sender_pub,omitempty"`
	MsgID        uint64              `json:"msg_id"`
	Epoch        uint64              `json:"epoch"`
	Timestamp    int64               `json:"timestamp"`
	Payload      []byte              `json:"payload"`
	Signature    []byte              `json:"sig,omitempty"`
}

// Signer produces identity signatures; *swarm.Swarm satisfies it.
type Signer interface {
	CreateSignature(data []byte) ([]byte, error)
	GetMyPubKey() types.PeerPublicKey
}

// StreamAnnouncePayload notifies the room of an active video or screen stream.
type StreamAnnouncePayload struct {
	StreamID    string               `json:"stream_id"`
	Broadcaster types.PeerID         `json:"broadcaster"`
	MediaType   string               `json:"media_type"` // "screen" | "camera"
	BitrateKbps int                  `json:"bitrate_kbps"`
	Width       int                  `json:"width,omitempty"`
	Height      int                  `json:"height,omitempty"`
	FPS         int                  `json:"fps,omitempty"`
	Codec       string               `json:"codec,omitempty"`
	QualityID   string               `json:"quality_id,omitempty"`
	Profile     tree.PeerNodeProfile `json:"profile"`
	// RefRecovery says the broadcaster answers ref_invalidate; without it a viewer does not ask.
	RefRecovery bool `json:"ref_recovery,omitempty"`
}

// RefInvalidatePayload names, in RTP timestamps of a stream's video, the newest picture the asker
// has whole with everything it refers to (AfterTS) and the newest it has seen anything of (SeenTS).
type RefInvalidatePayload struct {
	StreamID string `json:"stream_id"`
	AfterTS  uint32 `json:"after_ts"`
	SeenTS   uint32 `json:"seen_ts"`
}

// StreamSubscribePayload registers a subscriber for a specific stream.
type StreamSubscribePayload struct {
	StreamID   string               `json:"stream_id"`
	Subscriber types.PeerID         `json:"subscriber"`
	Profile    tree.PeerNodeProfile `json:"profile"`
}

// JoinPayload asks the coordinator for a place in the tree and proves knowledge of the room key.
type JoinPayload struct {
	Profile tree.PeerNodeProfile `json:"profile"`
	Proof   []byte               `json:"proof"`
	// KX is the member's X25519 key for this call, fresh per call: the coordinator seals each new
	// media key to it. A node without it (older) keeps the room key for the whole call.
	KX []byte `json:"kx,omitempty"`
	// SK is the member's Ed25519 key for this call, fresh per call: it signs every media unit the
	// member sends under a key handed out to members that all have one. Older nodes send none.
	SK []byte `json:"sk,omitempty"`
	// JoinSalt is 16 fresh random bytes per join: with the epoch secret and the member's ID it
	// derives the member's media sender key on call/2 (media v3, services.md 9.2). Nothing reads it
	// on v1.
	JoinSalt []byte `json:"join_salt,omitempty"`
	// DoorV and Ticket belong to the door of a voice room (services.md 9.4.13): the door's version this
	// node knows, and the signed ticket an opener gave it for the coordinator's challenge. A coordinator
	// that does not know doors ignores both.
	DoorV  int    `json:"door_v,omitempty"`
	Ticket []byte `json:"ticket,omitempty"`
}

// DoorManifestPayload carries the door's manifest: Blob is the manifest bytes followed by the coordinator's
// signature, Key the coordinator's device akey.
type DoorManifestPayload struct {
	Blob []byte `json:"blob"`
	Key  []byte `json:"key"`
}

// DoorChallengePayload is the coordinator's answer to a door_ask: the challenge for the asker's peer.
// Its envelope is signed by the coordinator's device key, which is what authenticates it.
type DoorChallengePayload struct {
	Peer types.PeerID `json:"peer"`
	Ch   []byte       `json:"ch"`
}

// MediaKeyPayload carries a new media key for one member: Eph is the coordinator's ephemeral
// X25519 key and Sealed the key under AES-GCM keyed from both (see call.sealMediaKey). KeyEpoch
// only grows; a member ignores one it has seen or passed. Signers, when the key went to members that
// all sign, names every one's signing key (JoinPayload.SK): units under the key must carry their
// sender's signature. Without it (an older coordinator, or a member without a key) they carry none.
type MediaKeyPayload struct {
	KeyEpoch uint64                  `json:"key_epoch"`
	Eph      []byte                  `json:"eph"`
	Sealed   []byte                  `json:"sealed"`
	Signers  map[types.PeerID][]byte `json:"signers,omitempty"`
}

// KeyAckPayload confirms the media key of one epoch: a member telling the coordinator it has it.
type KeyAckPayload struct {
	Epoch uint64 `json:"epoch"`
}

// RoomSyncPayload brings a joiner or a lagging member up to date in one message.
type RoomSyncPayload struct {
	Voice     *tree.TreeManifest      `json:"voice"`
	Streams   []*tree.StreamManifest  `json:"streams"`
	Announces []StreamAnnouncePayload `json:"announces"`
}

// ReparentPayload asks the coordinator to feed a stream to the sender through another relay.
type ReparentPayload struct {
	StreamID string       `json:"stream_id"`
	Avoid    types.PeerID `json:"avoid"`
	Reason   string       `json:"reason"` // "silent" (watchdog) | "user" (switch relay button)
}

// ReportPayload flags a member as sending spam or garbage media.
// NackPayload asks a node's parent on a stream tree to resend lost units from its retransmit ring.
type NackPayload struct {
	StreamID string            `json:"stream_id"`
	Lost     []media.NackEntry `json:"lost"`
}

// StreamFeedbackPayload carries the paths of a subtree of a stream's viewers.
type StreamFeedbackPayload struct {
	StreamID string           `json:"stream_id"`
	Reports  []ViewerFeedback `json:"reports"`
	// Layered says the sender reads the temporal-layer cap of the fragments it is sent, and so does
	// every child of its on the stream: its parent may leave layers out for it. Older nodes leave
	// it out and get the whole stream.
	Layered bool `json:"layered,omitempty"`
}

// MaxFeedbackReports bounds the viewers one report names.
const MaxFeedbackReports = 64

// ViewerFeedback is one viewer's path over the last media.FeedbackInterval: how congested it is
// (media.Congestion), what arrived the first time, the share lost before resends and the queue.
type ViewerFeedback struct {
	Viewer  types.PeerID `json:"viewer"`
	Level   uint8        `json:"level"`
	Kbps    int          `json:"kbps,omitempty"`
	Loss    float32      `json:"loss,omitempty"`
	DelayMs int          `json:"delay_ms,omitempty"`
	// FirstLoss is the share of units that did not come the first time: rebuilt from parity or asked for again.
	FirstLoss float32 `json:"first_loss,omitempty"`
}

// StreamWeakPayload names the viewers of a stream whose path cannot carry it.
type StreamWeakPayload struct {
	StreamID string         `json:"stream_id"`
	Weak     []types.PeerID `json:"weak"`
}

type ReportPayload struct {
	Target types.PeerID `json:"target"`
	Reason string       `json:"reason"`
}

// VADPayload communicates speaker state to illuminate avatar and route audio.
type VADPayload struct {
	Speaker  types.PeerID `json:"speaker"`
	Speaking bool         `json:"speaking"`
	AudioDb  float32      `json:"audio_db"`
	// Pad evens the length of a constant voice's indicator; receivers ignore it.
	Pad string `json:"pad,omitempty"`
}

// CoordinatorHeartbeatPayload carries room liveness and a digest of the room state. Signals are
// delivered unordered, so members compare the digest with their replicas and ask for a
// RoomSync when they missed or misordered an update.
type CoordinatorHeartbeatPayload struct {
	Coordinator types.PeerID      `json:"coordinator"`
	Epoch       uint64            `json:"epoch"`
	Streams     map[string]uint64 `json:"streams,omitempty"` // stream ID -> tree epoch
	// Members is how many members the coordinator leads, itself included (0 from older builds):
	// two coordinators that each lead alone settle which one the other joins by epoch and ID.
	Members int `json:"members,omitempty"`
}

// JoinProof binds a member identity to the room key without revealing the key.
func JoinProof(roomKey []byte, callID string, member types.PeerID) []byte {
	mac := hmac.New(sha256.New, roomKey)
	mac.Write([]byte("echofog-call-join\x00"))
	mac.Write([]byte(callID))
	mac.Write(member[:])
	return mac.Sum(nil)
}

// VerifyJoinProof checks a JoinProof in constant time.
func VerifyJoinProof(roomKey []byte, callID string, member types.PeerID, proof []byte) bool {
	return hmac.Equal(JoinProof(roomKey, callID, member), proof)
}

// EncodeSignal builds an unsigned envelope (offline tests and legacy callers).
func EncodeSignal(action SignalAction, callID string, sender types.PeerID, epoch uint64, data any) ([]byte, error) {
	return EncodeSignedSignal(nil, action, callID, sender, epoch, data)
}

// EncodeSignedSignal builds an envelope and signs it when a signer is provided.
func EncodeSignedSignal(signer Signer, action SignalAction, callID string, sender types.PeerID, epoch uint64, data any) ([]byte, error) {
	var payloadBytes []byte
	if data != nil {
		var err error
		if payloadBytes, err = json.Marshal(data); err != nil {
			return nil, err
		}
	}

	env := CallSignalEnvelope{
		Action:    action,
		CallID:    callID,
		Sender:    sender,
		MsgID:     rand.Uint64(), // #nosec G404 -- an id for de-duplication, not a secret
		Epoch:     epoch,
		Timestamp: time.Now().UnixMilli(),
		Payload:   payloadBytes,
	}
	if signer != nil {
		env.SenderPubKey = signer.GetMyPubKey()
		sig, err := signer.CreateSignature(env.signingBytes())
		if err != nil {
			return nil, err
		}
		env.Signature = sig
	}
	return json.Marshal(env)
}

func (e *CallSignalEnvelope) signingBytes() []byte {
	c := *e
	c.Signature = nil
	b, _ := json.Marshal(c)
	return b
}

// Verify checks that the envelope was signed by the identity behind Sender.
func (e *CallSignalEnvelope) Verify() error {
	if len(e.Signature) == 0 || e.SenderPubKey == (types.PeerPublicKey{}) {
		return ErrSenderMissing
	}
	if types.PeerPubKeyToID(e.SenderPubKey) != e.Sender {
		return ErrBadSignature
	}
	if !ed25519.Verify(e.SenderPubKey[:], e.signingBytes(), e.Signature) {
		return ErrBadSignature
	}
	return nil
}

func DecodeSignal(data []byte) (*CallSignalEnvelope, error) {
	if len(data) == 0 {
		return nil, errors.New("empty signal data")
	}
	var env CallSignalEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, err
	}
	return &env, nil
}
