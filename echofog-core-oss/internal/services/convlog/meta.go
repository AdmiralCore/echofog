package convlog

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"sort"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// Conversation kinds.
const (
	KindDM    = "dm"
	KindGroup = "group"
)

// Conv tells the log which conversation an event belongs to and who takes part in it.
type Conv struct {
	ID    ConvID
	Kind  string       // KindDM or KindGroup
	Peer  types.PeerID // KindDM: the other participant
	Group string       // KindGroup: the group id
}

// DM is the direct conversation between self and peer.
func DM(self, peer types.PeerID) Conv {
	return Conv{ID: DMConv(self, peer), Kind: KindDM, Peer: peer}
}

// Group is the conversation of a group.
func Group(groupID string) Conv {
	return Conv{ID: GroupConv(groupID), Kind: KindGroup, Group: groupID}
}

// Meta is the state of one conversation: what the log holds and where the reader is.
type Meta struct {
	Conv  string `json:"conv"`
	Kind  string `json:"kind"`
	Peer  string `json:"peer,omitempty"`  // KindDM: the other peer id hex
	Group string `json:"group,omitempty"` // KindGroup

	// VV is the version vector: per author (peer id hex), the highest seq held with no gap below.
	VV map[string]uint64 `json:"vv,omitempty"`
	// Max is the highest seq held per author, gaps or not.
	Max map[string]uint64 `json:"max,omitempty"`
	// Tips are, per author, the heads of the chains held ("h" and the hash in hex: no held event of
	// theirs names it as prev) and the gaps ("g" and a hash named as prev whose event is not held),
	// sorted. Together they tell which events are held (services.md §10).
	Tips map[string][]string `json:"tips,omitempty"`
	// ChainForks: authors seen signing two events after one, and the number of the later one taken.
	// No client that keeps to the protocol does that.
	ChainForks map[string]uint64 `json:"chain_forks,omitempty"`
	// Forks: authors seen publishing two different events with one seq, and that seq.
	Forks map[string]uint64 `json:"forks,omitempty"`

	OwnSeq uint64 `json:"own_seq,omitempty"`
	// OwnHead is the full hash (hex) of the event OwnSeq numbers: what my next one names.
	OwnHead    string `json:"own_head,omitempty"`
	MaxLamport uint64 `json:"max_lamport,omitempty"`

	LastID      string `json:"last_id,omitempty"` // the newest top-level message
	LastLamport uint64 `json:"last_lamport,omitempty"`
	LastTS      int64  `json:"last_ts,omitempty"` // ms

	ReadLamport uint64 `json:"read_lamport,omitempty"` // everything up to here was read
	Unread      int    `json:"unread,omitempty"`
	// Mentions counts, apart from Unread, the unread messages that name me.
	Mentions int `json:"mentions,omitempty"`
	// ThreadMentions are the clocks of the unread mentions inside threads (a thread has no unread count
	// of its own); they are part of Mentions and drop out once the reader passes them.
	ThreadMentions []uint64 `json:"thread_mentions,omitempty"`

	// Rebuild: a membership change arrived that sits before events already applied; the views are
	// computed again from the stored events (see Log.rebuild).
	Rebuild bool `json:"rebuild,omitempty"`
	// Closed: the owner closed the group (group.close); it takes nothing beyond the close vector.
	Closed bool `json:"closed,omitempty"`
	// Pixels counts the pixel wall records kept per author (peer id hex), PixelCfgs the settings among them: the budget.
	Pixels    map[string]uint32 `json:"pixels,omitempty"`
	PixelCfgs map[string]uint32 `json:"pixel_cfgs,omitempty"`
	// HeldLamport is the highest clock of an event kept without effects (not allowed, yet): a
	// membership event at or below it may change what that event was allowed to do.
	HeldLamport uint64 `json:"held_lamport,omitempty"`

	// Unknown counts, per author, the events of kinds this build does not know that were taken.
	Unknown map[string]uint32 `json:"unknown,omitempty"`
	// Reaches counts, per author, the reach events taken (reach.go).
	Reaches map[string]uint32 `json:"reaches,omitempty"`

	// Chans: a group's channels other than the main one, where each ends and where its reader is.
	Chans map[string]*ChanStat `json:"chans,omitempty"`

	// Clean is metaClean once the stored events hold no bodyless copy that an older build kept (see
	// Log.heal).
	Clean int `json:"clean,omitempty"`
}

func newMeta(c Conv) *Meta {
	m := &Meta{Conv: c.ID.String(), Kind: c.Kind, VV: map[string]uint64{}, Max: map[string]uint64{}, Clean: metaClean}
	switch c.Kind {
	case KindDM:
		m.Peer = peerHex(c.Peer)
	case KindGroup:
		m.Group = c.Group
	}
	return m
}

func (m *Meta) init() {
	if m.VV == nil {
		m.VV = map[string]uint64{}
	}
	if m.Max == nil {
		m.Max = map[string]uint64{}
	}
}

const (
	tipHead = "h"
	tipGap  = "g"
	// maxMissing bounds the gaps of one author a Want asks to be filled.
	maxMissing = 32
	stateLen   = 16
)

func (m *Meta) addTip(author, tip string) {
	if m.Tips == nil {
		m.Tips = map[string][]string{}
	}
	tips := m.Tips[author]
	i := sort.SearchStrings(tips, tip)
	if i < len(tips) && tips[i] == tip {
		return
	}
	// copied: a Change holds the meta as it was
	out := make([]string, 0, len(tips)+1)
	out = append(append(append(out, tips[:i]...), tip), tips[i:]...)
	m.Tips[author] = out
}

func (m *Meta) dropTip(author, tip string) {
	tips := m.Tips[author]
	i := sort.SearchStrings(tips, tip)
	if i == len(tips) || tips[i] != tip {
		return
	}
	m.Tips[author] = append(append([]string(nil), tips[:i]...), tips[i+1:]...)
}

// state is the fingerprint of an author's tips.
func (m *Meta) state(author string) []byte {
	tips := m.Tips[author]
	if len(tips) == 0 {
		return nil
	}
	h := sha256.New()
	for _, kind := range []string{tipHead, tipGap} {
		for _, t := range tips {
			if t[:1] == kind {
				b, _ := hex.DecodeString(t[1:])
				h.Write(b)
			}
		}
		h.Write([]byte{0})
	}
	return h.Sum(nil)[:stateLen]
}

// tipsOf are the hashes of author's tips of one kind.
func (m *Meta) tipsOf(author, kind string) []chainHash {
	var out []chainHash
	for _, t := range m.Tips[author] {
		if t[:1] != kind {
			continue
		}
		var h chainHash
		if b, err := hex.DecodeString(t[1:]); err == nil && len(b) == hashLen {
			copy(h[:], b)
			out = append(out, h)
		}
	}
	return out
}

func (m *Meta) hasGaps() bool {
	for _, tips := range m.Tips {
		for _, t := range tips {
			if t[:1] == tipGap {
				return true
			}
		}
	}
	return false
}

// authors are those of whom an event is held.
func (m *Meta) authors() []string {
	var out []string
	for a, tips := range m.Tips {
		if len(tips) > 0 {
			out = append(out, a)
		}
	}
	for a, n := range m.VV {
		if n > 0 && len(m.Tips[a]) == 0 {
			out = append(out, a)
		}
	}
	sort.Strings(out)
	return out
}

// Digest is a short fingerprint of what the log holds: two replicas with the same one hold the same
// events.
func (m *Meta) Digest() []byte {
	h := sha256.New()
	for _, a := range m.authors() {
		h.Write([]byte(a))
		h.Write(binary.BigEndian.AppendUint64(nil, m.VV[a]))
		h.Write(m.state(a))
	}
	return h.Sum(nil)[:stateLen]
}

func peerHex(id types.PeerID) string { return hex.EncodeToString(id[:]) }
