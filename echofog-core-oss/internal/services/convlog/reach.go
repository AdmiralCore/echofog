package convlog

import "google.golang.org/protobuf/proto"

// KindReach says how a member without a listener is reached (docs/protocol/v2/drafts/reach-card.md
// §7): infrastructure, not content, so every member may write it, also one who may not write
// messages. An older build keeps and forwards it as a kind it does not know.
const KindReach uint32 = 14

// Bounds of a reach record.
const (
	// MaxReachCard bounds the card of a record.
	MaxReachCard = 1024
	// ReachSecretLen is the length of the secret of a group pass.
	ReachSecretLen = 16
	// MaxReachBody bounds an encoded ReachBody.
	MaxReachBody = MaxReachCard + 128
	// MaxReachPerAuthor bounds the reach events one author may have in one group, as events of an
	// unknown kind are bounded: an older record is stripped of its body when a newer one comes, so
	// each costs little, and the bound keeps their number from growing without end.
	MaxReachPerAuthor = MaxUnknownPerAuthor
)

// Reach is the record of one member that counts now: the latest one.
type Reach struct {
	// Card is the invitation card of the member's device; the reader verifies it before use.
	Card []byte `json:"c"`
	// Secret is the secret of the member's group pass. It is a credential: never log it.
	Secret []byte `json:"s"`
	// Relay is the node ID of the entry node the member registered at.
	Relay    []byte `json:"r"`
	NotAfter uint64 `json:"e"`
	Reg      Reg    `json:"g"`
}

// EncodeReachBody builds the body of a reach event.
func EncodeReachBody(card, secret, relay []byte, notAfter uint64) []byte {
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(&ReachBody{Card: card, Secret: secret, Relay: relay, NotAfter: notAfter})
	if err != nil {
		return nil
	}
	return b
}

// AppendReach writes this member's reach record into a group's log; an empty body withdraws it.
func (l *Log) AppendReach(c Conv, body []byte) ([]byte, EventID, error) {
	return nil, EventID{}, ErrForbidden
}

// Reaches is the record of every author who has one, by identity key. Whether the author is still a
// member is for the caller.
func (l *Log) Reaches(c Conv) map[[32]byte]Reach { return nil }

// ExportFile is Export for a file that leaves the group (a .fogzip): the reach records stay in.
func (l *Log) ExportFile(c Conv, maxBytes int) [][]byte { return l.Export(c, maxBytes) }
