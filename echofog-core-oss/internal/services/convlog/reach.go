package convlog

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/echofog/echofog-core/internal/storage"
	"google.golang.org/protobuf/proto"
)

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
	// The mail part, absent from records of members that name none.
	Anchors []ReachMail `json:"m,omitempty"`
	Queue   *ReachBox   `json:"q,omitempty"`
	SealKey []byte      `json:"k,omitempty"`
}

// ReachMail is an anchor of a member.
type ReachMail struct {
	Node []byte `json:"n"`
	HS   []byte `json:"h"`
}

// ReachBox is the queue of a member for the group.
type ReachBox struct {
	Anchor   []byte `json:"a"`
	Queue    []byte `json:"q"`
	NotAfter uint64 `json:"e"`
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
	if c.Kind != KindGroup {
		return nil, EventID{}, ErrForbidden
	}
	if len(body) == 0 {
		body = nil
	}
	return l.Append(c, Draft{Kind: KindReach, Body: body})
}

// reachRecord is what is stored for one author: Pub names the author, an empty Card says the
// record was withdrawn.
type reachRecord struct {
	Pub []byte `json:"a"`
	Reach
}

// checkReachBody reads the body of a reach event. The rules are the same for everybody and do not
// depend on the time: whether the card is good now is for the reader.
func checkReachBody(body []byte) (*ReachBody, error) {
	var b ReachBody
	if len(body) > MaxReachBody || proto.Unmarshal(body, &b) != nil ||
		len(b.Card) == 0 || len(b.Card) > MaxReachCard || len(b.Secret) != ReachSecretLen || len(b.Relay) != 32 || b.NotAfter == 0 {
		return nil, ErrBadBody
	}
	return &b, nil
}

// applyReach keeps the latest record of an author. The body of every other one is stripped, so one
// secret per author stays in the log.
func (l *Log) applyReach(t *txn, e *Event, author string, own bool, mode applyMode, store *[]byte) error {
	if t.c.Kind != KindGroup {
		return ErrForbidden
	}
	if e.Body == nil && len(e.BodyHash) != 0 {
		return nil // an older record: its body went when a newer one came
	}
	next := Reach{Reg: Reg{L: e.Lamport, A: author, S: e.Seq, TS: e.TsMs}}
	if len(e.Body) != 0 {
		b, err := checkReachBody(e.Body)
		if err != nil {
			return err
		}
		next.Card, next.Secret, next.Relay, next.NotAfter = b.Card, b.Secret, b.Relay, b.NotAfter
	}
	if mode == modeNew && !own {
		if t.meta.Reaches[author] >= MaxReachPerAuthor {
			// Past the bound an event is kept without its body and counts no more: refusing it would
			// stop the author's version vector, and everything they write after it.
			if len(e.Body) != 0 {
				if out, err := Encode(Strip(e)); err == nil {
					*store = out
				}
			}
			return nil
		}
		if t.meta.Reaches == nil {
			t.meta.Reaches = map[string]uint32{}
		}
		t.meta.Reaches[author]++
	}
	ba := l.ba(author)
	key := reachKey(t.bc, ba)
	if cur, ok := t.reach(key); ok {
		switch {
		case cur.Reg.S == next.Reg.S && cur.Reg.A == next.Reg.A && cur.Reg.L == next.Reg.L:
			return nil // the same event again (a rebuild)
		case !next.Reg.after(cur.Reg):
			if len(e.Body) != 0 {
				if out, err := Encode(Strip(e)); err == nil {
					*store = out
				}
			}
			return nil
		default:
			if len(cur.Card) != 0 {
				t.strip(eventKey(t.bc, ba, cur.Reg.S))
			}
		}
	}
	raw, err := json.Marshal(reachRecord{Pub: e.Author, Reach: next})
	if err != nil {
		return err
	}
	t.put(key, raw)
	return nil
}

// upgradeReach takes the full copy of a reach event whose stripped copy came first: whoever passes
// events on could otherwise hide the record of another member for good. It counts when it is not
// older than the record kept.
func (l *Log) upgradeReach(c Conv, bc string, e *Event, raw []byte) *Change {
	if _, err := checkReachBody(e.Body); err != nil {
		return nil
	}
	author := peerHex(AuthorID(e))
	ekey := eventKey(bc, l.ba(author), e.Seq)
	kept, err := l.st.Get(ekey)
	if err != nil {
		return nil
	}
	var old Event
	if proto.Unmarshal(kept, &old) != nil || !Stripped(&old) {
		return nil
	}
	t := l.newTxn(c, bc, l.loadMeta(bc, c))
	if cur, ok := t.reach(reachKey(bc, l.ba(author))); ok && cur.Reg.after(Reg{L: e.Lamport, A: author, S: e.Seq, TS: e.TsMs}) {
		return nil // a newer record counts: the body of this one stays out
	}
	store := raw
	if l.applyReach(t, e, author, false, modeReplay, &store) != nil {
		return nil
	}
	t.head = append(t.head, storage.Entry{Key: ekey, Value: store})
	if t.commit(nil, "") != nil {
		return nil
	}
	return t.change()
}

// reach is the stored record under key as this transaction sees it.
func (t *txn) reach(key []byte) (reachRecord, bool) {
	var cur reachRecord
	known := false
	if raw, err := t.l.st.Get(key); err == nil && json.Unmarshal(raw, &cur) == nil {
		known = true
	}
	for _, s := range t.sets {
		if strings.Compare(string(s.Key), string(key)) == 0 && json.Unmarshal(s.Value, &cur) == nil {
			known = true
		}
	}
	return cur, known
}

// Reaches is the record of every author who has one, by identity key. Whether the author is still a
// member is for the caller.
func (l *Log) Reaches(c Conv) map[[32]byte]Reach {
	if c.Kind != KindGroup {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entries, err := l.st.FindValues(reachPrefix(l.bc(c.ID)), 0)
	if err != nil {
		return nil
	}
	out := map[[32]byte]Reach{}
	for _, en := range entries {
		var r reachRecord
		if json.Unmarshal(en.Value, &r) != nil || len(r.Pub) != authorLen || len(r.Card) == 0 {
			continue
		}
		out[[32]byte(r.Pub)] = r.Reach
	}
	return out
}

// isReach says whether an encoded event is a reach record.
func isReach(raw []byte) bool {
	var e Event
	return proto.Unmarshal(raw, &e) == nil && e.Kind == KindReach
}

// ExportFile is Export for a file that leaves the group (a .fogzip): the reach records stay in. They
// hold the secrets by which the members are reached, and the file may have no password.
func (l *Log) ExportFile(c Conv, maxBytes int) [][]byte {
	var out [][]byte
	size := 0
	for _, raw := range l.Export(c, math.MaxInt) {
		if isReach(raw) {
			continue
		}
		if size+len(raw) > maxBytes {
			break
		}
		size += len(raw)
		out = append(out, raw)
	}
	return out
}
