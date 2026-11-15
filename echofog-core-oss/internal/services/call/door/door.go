// Package door is the door of a voice room (MSG-KNOCK-1b, docs/protocol/v2/services.md §9.4): the bound
// call id, the ticket, the coordinator's challenges and seats, the receiver's queue of knocks, the door
// manifest, the election of a coordinator that keeps the door, and the strict reader of the door's
// announcements. It knows no group and no network: the layer above gives it a view of the group log.
package door

import (
	"crypto/ed25519"
	"io"
	"time"
)

type (
	Node = [32]byte // an account: SHA-256(0x01 ‖ public key)
	Peer = [32]byte // a device: SHA-256(akey)
)

// IDPrefix begins the id of every call with a door.
const IDPrefix = "d1."

// Group is the coordinator's view of the group log. A coordinator without a copy of it has HasLog false.
type Group interface {
	HasLog() bool
	Member(Node) bool    // a member of the group that may speak in the room
	Moderator(Node) bool // holds the right Manage
}

// Config makes a Door.
type Config struct {
	CallID, Group, Room string
	Starter             Node
	Log                 Group
	Now                 func() time.Time
	Rand                io.Reader
}

// Door is the coordinator's side of a call with a door.
type Door struct{}

func New(Config) *Door { return &Door{} }

// CallID is the bound id of a call with a door.
func CallID(starter Node, group, room string, salt [16]byte) string { return "" }

// ValidID says whether id has the form of a door id.
func ValidID(id string) bool { return false }

// Ask issues a challenge to a device; ok is false when the coordinator stays silent.
func (d *Door) Ask(peer Peer, node Node) (ch [16]byte, ok bool) { return }

// Join verifies a ticket and seats the peer. why names the first failed step (tests only; on the wire a
// refusal is silence). sk is the per-call media signing key of the joiner; msgID names a relayed message.
func (d *Door) Join(peer Peer, node Node, ticket, sk []byte, msgID string) (ok bool, why string) {
	return false, "unimplemented"
}

func (d *Door) Seated(Peer) bool          { return false }
func (d *Door) Seats() []Peer             { return nil }
func (d *Door) Leave(Peer)                {}
func (d *Door) Silent(Peer)               {}
func (d *Door) NodeLeftGroup(Node) []Peer { return nil }

// Ticket is the signed permission to enter.
type Ticket struct {
	Ver                 byte
	CallID, Group, Room string
	Peer                Peer
	Node                Node
	OpenerKey           [33]byte
	Challenge           [16]byte
}

func (t Ticket) Sign(priv ed25519.PrivateKey) []byte { return nil }

// Knocks is the queue of knocks an opener holds.
type Knock struct {
	From Node
	Peer Peer
	Ch   [16]byte
	At   time.Time
}

type NodeLimiter struct{}

func NewNodeLimiter(func() time.Time) *NodeLimiter { return &NodeLimiter{} }

type Knocks struct{}

func NewKnocks(now func() time.Time, lim *NodeLimiter) *Knocks { return &Knocks{} }
func (k *Knocks) Accept(from Node, kp Peer, ch [16]byte) bool  { return false }
func (k *Knocks) Cancel(from Node)                             {}
func (k *Knocks) Waiting() []Knock                             { return nil }
func (k *Knocks) Take(from Node) (Knock, bool)                 { return Knock{}, false }

// Manifest is the door part of the coordinator's signed manifest.
type Entry struct {
	Peer  Peer
	Extra []byte
}

type Manifest struct {
	CallID                string
	Starter               Node
	Salt                  [16]byte
	Seq, Epoch            uint64
	Seats, Removed, Grace []Entry
}

func (m Manifest) Bytes() []byte                               { return nil }
func (m Manifest) Sign(priv ed25519.PrivateKey) []byte         { return nil }
func ParseManifest(b []byte) (Manifest, error)                 { return Manifest{}, nil }
func VerifyManifest(pub ed25519.PublicKey, b, sig []byte) bool { return false }

// Candidate is what a survivor announces in the coordinator-election signal.
type Candidate struct {
	Peer   Peer
	Seq    uint64
	HasLog bool
	DoorV  int
}

func Elect(seats []Peer, cands []Candidate) (Peer, bool) { return Peer{}, false }

// Alive is an `alive` a knocker has seen.
type Alive struct {
	Peer Peer
	At   time.Time
}

func Candidates(starterD, manifestD *Peer, seen []Alive, now time.Time) [][]Peer { return nil }

func SignChallenge(priv ed25519.PrivateKey, callID string, peer Peer, ch [16]byte) (dk, sig []byte) {
	return nil, nil
}
func VerifyChallenge(asked Peer, dk, sig []byte, callID string, peer Peer, ch [16]byte) bool {
	return false
}

// Msg is a door announcement read strictly.
type Msg struct {
	K, G, R, C string
	D, F, SL   string
	KP, CH, TK string
	DV         int
	HasDV      bool
}

func DecodeMsg(md string) (Msg, bool) { return Msg{}, false }

// test hooks
func (d *Door) injectChallenge(Peer, [16]byte, time.Duration) {}
func (d *Door) outstandingOf(Node) int                        { return 0 }
func (d *Door) outstanding() int                              { return 0 }
func (k *Knocks) stateSize() int                              { return 1 }
