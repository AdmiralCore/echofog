package objects

import (
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// ErrNotImplemented marks a declared function that has no body yet.
var ErrNotImplemented = errors.New("objects: not implemented")

// LabelAnchors is the label of the anchors object.
const LabelAnchors = "echofog/anchors/1"

// ErrOldSeq reports an anchors object older than the one already known.
var ErrOldSeq = errors.New("objects: older than the known object")

// Operator classes of an anchor.
const (
	OperatorOurs      uint32 = 1
	OperatorVolunteer uint32 = 2
)

// Bounds of an anchors object.
const (
	MaxAnchors       = 2
	MaxAnchorAddrs   = 4
	MaxAnchorsObject = 640
)

// Anchor is one mailbox relay an account receives mail on.
type Anchor struct {
	Node     [32]byte
	HS       [32]byte // Noise static key
	MaskKey  [32]byte
	Addrs    []*pb.Addr
	Operator uint32
}

// Anchors is a verified echofog/anchors/1 object, signed by the account key.
type Anchors struct {
	Env      *Envelope
	Account  keys.AKey
	NodeID   [32]byte
	Seq      uint64
	NotAfter uint64
	List     []Anchor
}

// VerifyAnchors verifies an anchors object: the signature, the lifetime, the bounds, and that it is
// not older than knownSeq (zero: none is known).
func VerifyAnchors(b []byte, now time.Time, knownSeq uint64) (*Anchors, error) {
	return nil, ErrNotImplemented
}

// SealAnchors encodes and signs an anchors object with the account key.
func SealAnchors(account *keys.Signer, seq, notAfter uint64, list []Anchor) ([]byte, error) {
	return nil, ErrNotImplemented
}
