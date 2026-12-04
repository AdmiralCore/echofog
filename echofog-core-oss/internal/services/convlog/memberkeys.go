package convlog

import "errors"

// KindMemberKeys carries the keys of a member that letters to it are sealed to and that do not fit
// its reach record. Like a reach record it is infrastructure: every member writes it.
const KindMemberKeys uint32 = 18

// Bounds of a member keys record.
const (
	// MemberKEMLen is the length of an ML-KEM-768 encapsulation key.
	MemberKEMLen = 1184
	// MaxMemberKeysBody bounds an encoded MemberKeysBody.
	MaxMemberKeysBody = MemberKEMLen + 16
	// MaxReachAnchors bounds the anchors of a reach record.
	MaxReachAnchors = 2
	// SealKeyLen is the length of the X25519 sealing key of a reach record.
	SealKeyLen = 32
)

var errNotImplemented = errors.New("convlog: not implemented")

// ReachExt is the part of a reach record that says how letters reach a member.
type ReachExt struct {
	Anchors []*ReachAnchor
	Queue   *ReachQueue
	SealKey []byte
}

// EncodeReachBodyExt is EncodeReachBody with the mail part.
func EncodeReachBodyExt(card, secret, relay []byte, notAfter uint64, ext ReachExt) []byte {
	return nil
}

// EncodeMemberKeysBody builds the body of a member keys event.
func EncodeMemberKeysBody(kem []byte) []byte { return nil }

// AppendMemberKeys writes this member's keys into a group's log; an empty body withdraws them.
func (l *Log) AppendMemberKeys(c Conv, body []byte) ([]byte, EventID, error) {
	return nil, EventID{}, errNotImplemented
}

// MemberKEMKeys is the ML-KEM key of every author who has one, by identity key. Whether the author is
// still a member is for the caller.
func (l *Log) MemberKEMKeys(c Conv) map[[32]byte][]byte { return nil }
