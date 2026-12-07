package convlog

import (
	"encoding/hex"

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
	// Restoring: the record of the counters was damaged and they are not computed again yet.
	Restoring bool `json:"restoring,omitempty"`

	// VV is the version vector: per author (peer id hex), the highest seq held with no gap below.
	VV map[string]uint64 `json:"vv,omitempty"`
	// Max is the highest seq held per author, gaps or not.
	Max map[string]uint64 `json:"max,omitempty"`
	// ChainForks: authors seen signing two events after one, and the number of the later one taken.
	// No client that keeps to the protocol does that.
	ChainForks map[string]uint64 `json:"chain_forks,omitempty"`
	// Forks: authors seen publishing two different events with one seq, and that seq.
	Forks map[string]uint64 `json:"forks,omitempty"`

	OwnSeq uint64 `json:"own_seq,omitempty"`
	// OwnHead is the full hash (hex) of the event OwnSeq numbers: what my next one names.
	OwnHead string `json:"own_head,omitempty"`
	// OwnLocal: this copy has written an event of mine since it was made. From then on only what it
	// writes, or what continues the head, moves OwnHead: older events of mine that come from the
	// others afterwards belong to a chain this copy does not go on with.
	OwnLocal   bool   `json:"own_local,omitempty"`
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

	// Gen is the generation of the apply rules the stored views were computed by (groupmeta.go).
	Gen uint32 `json:"gen,omitempty"`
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
	// FutureDue is the time (unix ms) when the first event kept back for its date (ErrFuture) may count; 0 when none waits.
	FutureDue int64 `json:"future_due,omitempty"`
	// Waiting counts, by author, the operations that wait for their message (MaxWaitingPerAuthor).
	Waiting map[string]uint32 `json:"waiting,omitempty"`
	// ModDeleted is, by message and moderator, when this copy first applied the deletion (modEraseDelay).
	ModDeleted map[string]int64 `json:"mod_deleted,omitempty"`
	// Bare notes the tombstones whose replacement is not held (tombtrust.go): key author/kind/subject, the newest seq.
	Bare map[string]uint64 `json:"bare,omitempty"`

	// Unknown counts, per author, the events of kinds this build does not know that were taken.
	Unknown map[string]uint32 `json:"unknown,omitempty"`
	// Reaches counts, per author, the reach events taken (reach.go).
	Reaches map[string]uint32 `json:"reaches,omitempty"`
	// MemberKeys counts, per author, the member keys events taken (memberkeys.go).
	MemberKeys map[string]uint32 `json:"member_keys,omitempty"`

	// Chans: a group's channels other than the main one, where each ends and where its reader is.
	Chans map[string]*ChanStat `json:"chans,omitempty"`

	// Kept counts the events stored under their author and number (forks apart). Counted says it is whole: a
	// state an older build wrote has neither, and Log.Kept makes the count once.
	Kept    int  `json:"kept,omitempty"`
	Counted bool `json:"counted,omitempty"`

	// Clean is metaClean once the stored events hold no bodyless copy that an older build kept (see
	// Log.heal).
	Clean int `json:"clean,omitempty"`
}

func newMeta(c Conv) *Meta {
	m := &Meta{Conv: c.ID.String(), Kind: c.Kind, VV: map[string]uint64{}, Max: map[string]uint64{}, Gen: applyGen, Clean: metaClean, Counted: true}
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

func peerHex(id types.PeerID) string { return hex.EncodeToString(id[:]) }

// holdUntil notes an event dated ts that waits for its date to come within the skew of this clock.
func (m *Meta) holdUntil(ts int64) {
	due := ts - maxFutureSkewMs
	if m.FutureDue == 0 || due < m.FutureDue {
		m.FutureDue = due
	}
}

// futureDue reports whether an event kept back for its date may count by now.
func (m *Meta) futureDue(now int64) bool { return m.FutureDue > 0 && now >= m.FutureDue }
