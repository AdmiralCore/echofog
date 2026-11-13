// Package achieve counts the personal and shared achievements of one account from the signed
// events of its conversation log (docs/protocol/v2/achievements.md). It never reads the network,
// the local wall clock or anything outside the log.
package achieve

import (
	"encoding/hex"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// Kinds of an achievement.
const (
	KindPersonal = "personal"
	KindShared   = "shared"
)

// The stable keys of version 1, in display order.
const (
	IDMessages1000 = "messages-1000"
	IDMidnight50   = "midnight-50"
	IDComboMaster  = "combo-master"
	IDYearTogether = "year-together"
	IDFirstCall    = "first-call"
	IDCircle10     = "circle-10"
)

// Item is one achievement as the screen shows it: no conversation, peer, name or file.
type Item struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Progress int    `json:"progress"`
	Goal     int    `json:"goal"`
	Unlocked bool   `json:"unlocked"`
	// At is the signed time (ms) at which the rule became true, or 0 when the goal is only a count.
	At int64 `json:"at,omitempty"`
}

// Options tells the counter who "I" am and whether personal achievements are hidden.
type Options struct {
	Self         string // my peer id, lowercase hex
	HidePersonal bool
}

// Counter accumulates one conversation at a time.
type Counter struct {
	opts Options
}

// New returns an empty counter.
func New(opts Options) *Counter { return &Counter{opts: opts} }

// Conversation counts the messages of one conversation. Call it once per conversation; the
// messages may arrive in any order.
func (c *Counter) Conversation([]convlog.Message) {}

// Items returns the definitions in display order, personal first.
func (c *Counter) Items() []Item { return nil }

// FromLog counts every conversation the log holds.
func FromLog(l *convlog.Log, opts Options) []Item { return nil }

// convOfMeta rebuilds the conversation a meta describes.
func convOfMeta(m convlog.Meta) (convlog.Conv, bool) {
	id, err := convlog.ParseConvID(m.Conv)
	if err != nil {
		return convlog.Conv{}, false
	}
	c := convlog.Conv{ID: id, Kind: m.Kind, Group: m.Group}
	if m.Kind == convlog.KindDM {
		raw, err := hex.DecodeString(m.Peer)
		if err != nil || len(raw) != len(types.PeerID{}) {
			return convlog.Conv{}, false
		}
		copy(c.Peer[:], raw)
	}
	return c, true
}
