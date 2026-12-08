package convlog

import (
	"bytes"
	"encoding/hex"
	"encoding/json"

	"google.golang.org/protobuf/proto"
)

// KindMemberKeys carries the keys of a member that letters to it are sealed to and that do not fit
// its reach record. Like a reach record it is infrastructure: every member writes it.
const KindMemberKeys uint32 = 18

// Bounds of the mail part of a reach record and of a member keys record.
const (
	// MemberKEMLen is the length of an ML-KEM-768 encapsulation key.
	MemberKEMLen = 1184
	// MaxMemberKeysBody bounds an encoded MemberKeysBody.
	MaxMemberKeysBody = MemberKEMLen + 16
	// MaxReachAnchors bounds the anchors of a reach record.
	MaxReachAnchors = 2
	// MaxAnchorCard bounds the card of an anchor a reach record carries.
	MaxAnchorCard = 1536
	// MaxReachBodyWithCards bounds an encoded record with the cards of its anchors; without them it
	// stays within MaxReachBody.
	MaxReachBodyWithCards = MaxReachBody + MaxReachAnchors*(MaxAnchorCard+4) + maxAdmitLen
	// maxAdmitLen bounds the encoded admission pointer of a record; it is counted apart from
	// MaxReachBody.
	maxAdmitLen = 64
	// SealKeyLen is the length of the X25519 sealing key of a reach record.
	SealKeyLen = 32

	reachNodeLen  = 32
	reachQueueLen = 16
)

// ReachExt is the part of a reach record that says how letters reach a member.
type ReachExt struct {
	Anchors []*ReachAnchor
	Queue   *ReachQueue
	SealKey []byte
	Admit   *AdmitPointer
}

// EncodeReachBodyExt is EncodeReachBody with the mail part.
func EncodeReachBodyExt(card, secret, relay []byte, notAfter uint64, ext ReachExt) []byte {
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(&ReachBody{Card: card, Secret: secret, Relay: relay, NotAfter: notAfter,
		Anchors: ext.Anchors, SpaceQueue: ext.Queue, SealKey: ext.SealKey, Admit: ext.Admit})
	if err != nil {
		return nil
	}
	return b
}

// withoutCards is the length of the encoded record without the cards of its anchors and its
// admission pointer.
func withoutCards(b *ReachBody) int {
	bare := proto.Clone(b).(*ReachBody)
	for _, a := range bare.Anchors {
		a.Card = nil
	}
	bare.Admit = nil
	return proto.Size(bare)
}

// ReachBodyFits says whether an encoded record is within the bounds of its length: MaxReachBody
// without the cards of its anchors, MaxReachBodyWithCards with them.
func ReachBodyFits(body []byte) bool {
	var b ReachBody
	if len(body) > MaxReachBodyWithCards || proto.Unmarshal(body, &b) != nil {
		return false
	}
	return len(body) <= MaxReachBody || withoutCards(&b) <= MaxReachBody
}

// validReachMail checks the mail part of a reach record: each part may be absent; a queue lies on
// one of the anchors.
func validReachMail(b *ReachBody) bool {
	if len(b.Anchors) > MaxReachAnchors || len(b.SealKey) != 0 && len(b.SealKey) != SealKeyLen {
		return false
	}
	if p := b.Admit; p != nil && (len(p.Anchor) != reachNodeLen || len(p.Token) != 16 || len(p.Sum) != 8) {
		return false
	}
	for i, a := range b.Anchors {
		if len(a.GetNode()) != reachNodeLen || len(a.GetHs()) != reachNodeLen || len(a.GetCard()) > MaxAnchorCard ||
			i > 0 && bytes.Equal(a.Node, b.Anchors[0].Node) {
			return false
		}
	}
	q := b.SpaceQueue
	if q == nil {
		return true
	}
	if len(q.Queue) != reachQueueLen || q.NotAfter == 0 {
		return false
	}
	for _, a := range b.Anchors {
		if bytes.Equal(a.Node, q.Anchor) {
			return true
		}
	}
	return false
}

// EncodeMemberKeysBody builds the body of a member keys event.
func EncodeMemberKeysBody(kem []byte) []byte {
	if len(kem) == 0 {
		return nil
	}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(&MemberKeysBody{Kem: kem})
	if err != nil {
		return nil
	}
	return b
}

// checkMemberKeysBody reads the body of a member keys event; the rules are the same for everybody.
func checkMemberKeysBody(body []byte) (*MemberKeysBody, error) {
	var b MemberKeysBody
	if len(body) > MaxMemberKeysBody || proto.Unmarshal(body, &b) != nil || len(b.Kem) != MemberKEMLen {
		return nil, ErrBadBody
	}
	return &b, nil
}

// AppendMemberKeys writes this member's keys into a group's log; an empty body withdraws them.
func (l *Log) AppendMemberKeys(c Conv, body []byte) ([]byte, EventID, error) {
	if c.Kind != KindGroup {
		return nil, EventID{}, ErrForbidden
	}
	if len(body) == 0 {
		body = nil
	}
	return l.Append(c, Draft{Kind: KindMemberKeys, Body: body})
}

// memberKeysRecord is what is stored for one author; an empty KEM says the keys were withdrawn.
type memberKeysRecord struct {
	Pub []byte `json:"a"`
	KEM []byte `json:"x,omitempty"`
	Reg Reg    `json:"g"`
}

// applyMemberKeys keeps the latest keys of an author, as applyReach keeps the latest reach record.
func (l *Log) applyMemberKeys(t *txn, e *Event, author string, own bool, mode applyMode, store *[]byte) error {
	if t.c.Kind != KindGroup {
		return ErrForbidden
	}
	if e.Body == nil && len(e.BodyHash) != 0 {
		return nil // an older record: its body went when a newer one came
	}
	next := memberKeysRecord{Pub: e.Author, Reg: Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs}}
	if len(e.Body) != 0 {
		b, err := checkMemberKeysBody(e.Body)
		if err != nil {
			return err
		}
		next.KEM = b.Kem
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	l.keepLatest(t, e, memberKeysKey(t.bc, l.ba(author)), next.Reg, raw, &t.meta.MemberKeys, author, own, mode, store)
	return nil
}

// MemberKEMKeys is the ML-KEM key of every author who has one, by identity key. Whether the author is
// still a member is for the caller.
func (l *Log) MemberKEMKeys(c Conv) map[[32]byte][]byte {
	if c.Kind != KindGroup {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entries, err := l.st.FindValues(memberKeysPrefix(l.bc(c.ID)), 0)
	if err != nil {
		return nil
	}
	out := map[[32]byte][]byte{}
	for _, en := range entries {
		var r memberKeysRecord
		if json.Unmarshal(en.Value, &r) != nil || len(r.Pub) != authorLen || len(r.KEM) == 0 {
			continue
		}
		out[[32]byte(r.Pub)] = r.KEM
	}
	return out
}
