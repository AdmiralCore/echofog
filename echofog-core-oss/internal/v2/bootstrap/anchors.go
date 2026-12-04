package bootstrap

import (
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
)

// The signed list of anchors and the rotation record of a release key.
const (
	// MaxAnchorEntries bounds the anchors of one list.
	MaxAnchorEntries = 256
	// MaxAnchorEntryAddrs bounds the addresses of one anchor.
	MaxAnchorEntryAddrs = 4
	// MaxOperatorID bounds an operator ID.
	MaxOperatorID = 32
)

var errNotImplemented = errors.New("bootstrap: not implemented")

// ListAnchor is one anchor of the official list.
type ListAnchor struct {
	Node     [32]byte
	HS       [32]byte
	Operator string
	ASN      uint32
	// Addrs are address entries (kind KindAddr).
	Addrs []Entry
}

// AnchorList is a verified signed list of anchors.
type AnchorList struct {
	Seq      uint64
	NotAfter uint64
	Signer   keys.AKey
	Anchors  []ListAnchor
	Raw      []byte
}

// SealAnchorList signs an anchor list text with a release key.
func SealAnchorList(s *keys.Signer, seq, notAfter uint64, text string) ([]byte, error) {
	return nil, errNotImplemented
}

// OpenAnchorList verifies raw against the release key set and parses its anchors.
func OpenAnchorList(raw []byte, release []keys.AKey, now time.Time) (*AnchorList, error) {
	return nil, errNotImplemented
}

// Rotation introduces a new release key; both the old key and the new one signed it.
type Rotation struct {
	Seq uint64
	Old keys.AKey
	New keys.AKey
}

// SealRotation builds a rotation record signed by both keys.
func SealRotation(old, next *keys.Signer, seq uint64) ([]byte, error) { return nil, errNotImplemented }

// OpenRotation verifies a rotation record whose old key is a current release key.
func OpenRotation(raw []byte, release []keys.AKey) (*Rotation, error) {
	return nil, errNotImplemented
}
