package convlog

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// A lane is one device of an account. Every device signs with the account key; the lane in the event
// keeps their sequences, chains and version vector apart, so two devices that write at once do not
// make two events of one (author, seq) (services.md §10.1).

// laneLen is the length of a lane; an event without one is in lane 0.
const laneLen = 8

// SetLane sets the lane of the events this log writes from now on: f is asked at every write and
// returns laneLen bytes, or nothing for lane 0 (an account on one device). nil removes it.
func (l *Log) SetLane(f func() []byte) {
	if f == nil {
		l.lane.Store(nil)
		return
	}
	l.lane.Store(&f)
}

// A writer is one chain of a conversation: an author in one lane. It is named by the author's peer id
// in hex, followed by the lane in hex when there is one; sequences, stored events, tips and the
// version vector go by it. What a member may do, and what is shown, goes by the author.

const authorHexLen = 2 * len(types.PeerID{})

func writerName(author types.PeerID, lane []byte) string {
	return peerHex(author) + hex.EncodeToString(lane)
}

func writerOf(e *Event) string { return writerName(AuthorID(e), e.Lane) }

func splitWriter(w string) (author, lane string) {
	if len(w) < authorHexLen {
		return w, ""
	}
	return w[:authorHexLen], w[authorHexLen:]
}

// writers are the writers of author of which the log holds an event, lane 0 first (always named).
func (m *Meta) writers(author types.PeerID) []string {
	a := peerHex(author)
	out := []string{a}
	for w := range m.Max {
		if len(w) > len(a) && w[:len(a)] == a {
			out = append(out, w)
		}
	}
	sort.Strings(out)
	return out
}

// maxOf is the highest sequence number held of author in any lane.
func (m *Meta) maxOf(author types.PeerID) uint64 {
	var n uint64
	for _, w := range m.writers(author) {
		n = max(n, m.Max[w])
	}
	return n
}

// ownChain is where one lane of this account stands.
type ownChain struct {
	OwnSeq uint64 `json:"own_seq,omitempty"`
	// OwnHead is the full hash (hex) of the event OwnSeq numbers: what my next one names.
	OwnHead string `json:"own_head,omitempty"`
	// OwnLocal: this copy has written an event of mine since it was made. From then on only what it
	// writes, or what continues the head, moves OwnHead: older events of mine that come from the
	// others afterwards belong to a chain this copy does not go on with.
	OwnLocal bool `json:"own_local,omitempty"`
}

// own is the state of this account's lane (hex; empty: lane 0).
func (m *Meta) own(lane string) *ownChain {
	if lane == "" {
		return &m.ownChain
	}
	if m.OwnLanes[lane] == nil {
		if m.OwnLanes == nil {
			m.OwnLanes = map[string]*ownChain{}
		}
		m.OwnLanes[lane] = &ownChain{}
	}
	return m.OwnLanes[lane]
}

// writeLane is the lane of the next event of this account.
func (l *Log) writeLane() []byte {
	if f := l.lane.Load(); f != nil {
		if b := (*f)(); len(b) == laneLen {
			return append([]byte(nil), b...)
		}
	}
	return nil
}

// latestOwn is the newest event held that this account wrote, in any lane: what the first event of a
// lane names, so that its chain goes back to the account's earlier ones. Call with l.mu held.
func (l *Log) latestOwn(bc string, meta *Meta) []byte {
	var out []byte
	var at uint64
	for _, w := range meta.writers(l.self) {
		if meta.Max[w] == 0 {
			continue
		}
		raw, err := l.st.Get(eventKey(bc, l.ba(w), meta.Max[w]))
		if err != nil {
			continue
		}
		e := &Event{}
		if proto.Unmarshal(raw, e) == nil && e.Lamport > at {
			h := hashOf(e)
			out, at = h[:], e.Lamport
		}
	}
	return out
}

// withLanes fills in, for a timeout of this account, the last event seen of each lane of its target:
// upto_seq counts in lane 0 only.
func (l *Log) withLanes(meta *Meta, body []byte) []byte {
	var b MemberBody
	if proto.Unmarshal(body, &b) != nil || b.Action != MemberTimeout || len(b.UptoLanes) != 0 {
		return body
	}
	target, ok := pubToID(b.Member)
	if !ok {
		return body
	}
	for _, w := range meta.writers(target) {
		_, lane := splitWriter(w)
		if raw, err := hex.DecodeString(lane); err == nil && len(raw) == laneLen && len(b.UptoLanes) < maxSeen {
			b.UptoLanes = append(b.UptoLanes, &SeqEntry{Lane: raw, Seq: meta.Max[w]})
		}
	}
	if len(b.UptoLanes) == 0 {
		return body
	}
	b.UptoSeq = min(b.UptoSeq, meta.Max[peerHex(target)])
	out, err := proto.Marshal(&b)
	if err != nil {
		return body
	}
	return out
}

// asideKey names in View.Aside the register of one writer on one subject.
func asideKey(writer string, kind uint32, emoji string) string {
	return strconv.FormatUint(uint64(kind), 10) + "/" + writer + "/" + emoji
}

func asideKind(key string) uint32 {
	k, _, _ := strings.Cut(key, "/")
	n, _ := strconv.ParseUint(k, 10, 32)
	return uint32(n)
}

// newestOf is the newest register of writer on a subject of v: the author's (slot; had: there is one) when that writer
// holds it, and the one set aside otherwise.
func (v *View) newestOf(writer string, kind uint32, emoji string, slot Reg, had bool) (Reg, bool) {
	if had && slot.A+slot.N == writer {
		return slot, true
	}
	r, ok := v.Aside[asideKey(writer, kind, emoji)]
	return r, ok
}

func (v *View) setAside(kind uint32, emoji string, r Reg) {
	if v.Aside == nil {
		v.Aside = map[string]Reg{}
	}
	r.Text = "" // only its place counts
	v.Aside[asideKey(r.A+r.N, kind, emoji)] = r
}

// maxLanes is how many lanes of one author a conversation takes, lane 0 among them.
const maxLanes = 16

// ErrTooManyLanes is an event of a lane over the limit of its author.
var ErrTooManyLanes = errors.New("the author has too many device lanes in this conversation")

// Lanes are the author's to name, so a conversation takes a limited number of each author's. The ones that count are
// those whose lowest clock is smallest (then the smaller lane): every replica ends with the same ones, whatever order the
// events came in.

func (m *Meta) noteLane(writer string, lamport uint64) {
	if first, ok := m.LaneFirst[writer]; ok && first <= lamport {
		return
	}
	if m.LaneFirst == nil {
		m.LaneFirst = map[string]uint64{}
	}
	m.LaneFirst[writer] = lamport
}

// laneFor says whether an event of author at lamport under writer is taken, and which lane of theirs it takes the place of.
func (m *Meta) laneFor(author types.PeerID, writer string, lamport uint64) (evict string, ok bool) {
	if _, held := m.LaneFirst[writer]; held || len(writer) == authorHexLen {
		return "", true
	}
	a, n, last := peerHex(author), 0, ""
	for w, first := range m.LaneFirst {
		if x, _ := splitWriter(w); x != a {
			continue
		}
		n++
		if last == "" || first > m.LaneFirst[last] || first == m.LaneFirst[last] && w > last {
			last = w
		}
	}
	if n < maxLanes-1 { // lane 0 has its place
		return "", true
	}
	if first := m.LaneFirst[last]; lamport < first || lamport == first && writer < last {
		return last, true
	}
	return "", false
}

// takeLane makes room for the lane of e, or refuses it. Call with l.mu held.
func (l *Log) takeLane(c Conv, bc string, e *Event) error {
	if len(e.Lane) == 0 {
		return nil
	}
	evict, ok := l.loadMeta(bc, c).laneFor(AuthorID(e), writerOf(e), e.Lamport)
	if !ok {
		return ErrTooManyLanes
	}
	if evict == "" || !l.known(c, bc, e) {
		return nil
	}
	return l.dropWriter(c, bc, evict)
}

// dropWriter takes every event of one writer out of c and marks it to be computed again. Call with l.mu held.
func (l *Log) dropWriter(c Conv, bc, writer string) error {
	var dels [][]byte
	for i, prefix := range [][]byte{eventPrefix(bc, l.ba(writer)), forkPrefix(bc)} {
		entries, err := l.st.FindValues(prefix, 0)
		if err != nil {
			return err
		}
		for _, en := range entries {
			e := &Event{}
			if proto.Unmarshal(en.Value, e) != nil || (i == 1 && writerOf(e) != writer) {
				continue
			}
			id := idOf(e)
			dels = append(dels, en.Key, indexKey(bc, id.String()), linkKey(bc, id))
			if p := prevOfEvent(e); p != (chainHash{}) {
				dels = append(dels, nextKey(bc, l.ba(writer), p))
			}
			if e.Kind == KindMember {
				dels = append(dels, memberKey(bc, e.Lamport, id.String()))
			}
			if cl := l.closeOf(bc); cl != nil && cl.ID == id.String() {
				dels = append(dels, closeKey(bc))
			}
		}
	}
	tips, err := l.st.FindValues(bs(tipPrefix(bc)), 0)
	if err != nil {
		return err
	}
	for _, en := range tips {
		if string(en.Value) == writer {
			dels = append(dels, en.Key)
		}
	}
	meta := l.loadMeta(bc, c)
	delete(meta.VV, writer)
	delete(meta.Max, writer)
	delete(meta.LaneFirst, writer)
	delete(meta.Forks, writer)
	delete(meta.ChainForks, writer)
	for k := range meta.Bare {
		if strings.HasPrefix(k, writer+"/") {
			delete(meta.Bare, k)
		}
	}
	if author, lane := splitWriter(writer); author == l.selfHex {
		delete(meta.OwnLanes, lane)
	}
	meta.Rebuild = true
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if err := l.st.Set(metaKey(bc), raw); err != nil {
		return err
	}
	delete(l.members, bc)
	return l.writeChunked(nil, dels)
}
