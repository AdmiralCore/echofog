package achieve

import (
	"encoding/hex"
	"sort"
	"time"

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

// Goals of version 1.
const (
	goalMessages = 1000
	goalMidnight = 50
	goalCombo    = 1
	goalYearDays = 365
	goalCall     = 1
	goalCircle   = 10
)

const (
	dayMs  = int64(24 * time.Hour / time.Millisecond)
	yearMs = goalYearDays * dayMs
	// comboN and comboWindowMs are the rule of docs/protocol/v2/combos.md §2.
	comboN        = 5
	comboWindowMs = 60_000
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

// Counter accumulates the log one conversation at a time. The answer is a pure function of the
// messages: no counter is stored, no reading clock enters it, and a fresh Counter over the same
// log gives the same items.
type Counter struct {
	opts Options

	// personal, across every conversation
	messages int
	midnight int
	comboAt  int64
	combo    bool

	// one conversation
	first, last int64
	selfSpoke   bool
	authors     map[string]int64 // author -> the first signed time seen
	callAt      int64
	callID      string
	call        bool

	// shared, across every conversation
	yearDays   int
	yearAt     int64
	year       bool
	callBestAt int64
	callBestID string
	callBest   bool
	circleN    int
	circleAt   int64
	circle     bool
}

// New returns an empty counter.
func New(opts Options) *Counter {
	return &Counter{opts: opts}
}

// Conversation counts the messages of one conversation. Call it once per conversation; the
// messages may arrive in any order.
func (c *Counter) Conversation(messages []convlog.Message) {
	c.first, c.last = 0, 0
	c.selfSpoke = false
	c.call, c.callAt, c.callID = false, 0, ""
	c.authors = make(map[string]int64, len(messages))

	for _, m := range messages {
		if c.callOf(m) {
			if !c.call || m.TS < c.callAt || (m.TS == c.callAt && m.ID < c.callID) {
				c.call, c.callAt, c.callID = true, m.TS, m.ID
			}
		}
		if !counted(m) {
			continue
		}
		if m.TS > 0 {
			if c.first == 0 || m.TS < c.first {
				c.first = m.TS
			}
			if m.TS > c.last {
				c.last = m.TS
			}
		}
		if m.Author != "" {
			if at, seen := c.authors[m.Author]; !seen || (m.TS > 0 && m.TS < at) {
				c.authors[m.Author] = m.TS
			}
		}
		// a combo is about the message, not only about me writing it: my reaction on anybody's
		// message counts, as long as the log proves the five people and their signed times
		if !c.opts.HidePersonal {
			if at, ok := comboAtOf(m, c.opts.Self); ok && (!c.combo || at < c.comboAt) {
				c.combo, c.comboAt = true, at
			}
		}
		if m.Author != c.opts.Self {
			continue
		}
		c.selfSpoke = true
		if c.opts.HidePersonal {
			continue
		}
		if c.messages < goalMessages {
			c.messages++
		}
		if m.TS > 0 {
			if h := time.UnixMilli(m.TS).UTC().Hour(); h < 4 {
				if c.midnight < goalMidnight {
					c.midnight++
				}
			}
		}
	}

	// year together: the signed span of this conversation
	if c.first > 0 && c.last > c.first {
		span := c.last - c.first
		days := int(span / dayMs)
		if days > goalYearDays {
			days = goalYearDays
		}
		if days > c.yearDays {
			c.yearDays = days
		}
		if span >= yearMs && (!c.year || c.first+yearMs < c.yearAt) {
			c.year, c.yearAt = true, c.first+yearMs
		}
	}

	// first call: the earliest signed invitation, ties by id so every device agrees
	if c.call && (!c.callBest || c.callAt < c.callBestAt ||
		(c.callAt == c.callBestAt && c.callID < c.callBestID)) {
		c.callBest, c.callBestAt, c.callBestID = true, c.callAt, c.callID
	}

	// circle: ten people wrote here, and I am one of them
	if c.selfSpoke {
		if n := len(c.authors); n > c.circleN {
			c.circleN = n
		}
		if len(c.authors) >= goalCircle {
			times := make([]int64, 0, len(c.authors))
			for _, at := range c.authors {
				times = append(times, at)
			}
			sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
			if at := times[goalCircle-1]; !c.circle || at < c.circleAt {
				c.circle, c.circleAt = true, at
			}
		}
	}
}

// Items returns the definitions in display order, personal first.
func (c *Counter) Items() []Item {
	var out []Item
	if !c.opts.HidePersonal {
		out = append(out,
			Item{ID: IDMessages1000, Kind: KindPersonal, Progress: c.messages, Goal: goalMessages, Unlocked: c.messages >= goalMessages},
			Item{ID: IDMidnight50, Kind: KindPersonal, Progress: c.midnight, Goal: goalMidnight, Unlocked: c.midnight >= goalMidnight},
			Item{ID: IDComboMaster, Kind: KindPersonal, Progress: boolInt(c.combo), Goal: goalCombo, Unlocked: c.combo, At: c.comboAt},
		)
	}
	out = append(out,
		Item{ID: IDYearTogether, Kind: KindShared, Progress: c.yearDays, Goal: goalYearDays, Unlocked: c.year, At: c.yearAt},
		Item{ID: IDFirstCall, Kind: KindShared, Progress: boolInt(c.callBest), Goal: goalCall, Unlocked: c.callBest, At: c.callBestAt},
		Item{ID: IDCircle10, Kind: KindShared, Progress: minInt(c.circleN, goalCircle), Goal: goalCircle, Unlocked: c.circle, At: c.circleAt},
	)
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// counted is a message a person wrote: an ordinary text or a file. System lines, call invitations,
// deleted messages and imported legacy history are not messages for these goals.
func counted(m convlog.Message) bool {
	if m.Deleted || m.Legacy {
		return false
	}
	return m.Kind == "text" || m.Kind == "file"
}

// callOf is the signed invitation to a call (a message whose text is the call link).
func (c *Counter) callOf(m convlog.Message) bool {
	return !m.Deleted && !m.Legacy && m.Kind == "call"
}

// comboAtOf returns the time of the fifth reaction of a burst this person is part of.
func comboAtOf(m convlog.Message, self string) (int64, bool) {
	if m.Deleted || m.Legacy || (m.Kind != "text" && m.Kind != "file") {
		return 0, false
	}
	type holder struct {
		who string
		at  int64
	}
	best, found := int64(0), false
	for _, r := range m.Reactions {
		if len(r.By) < comboN || len(r.At) < len(r.By) {
			continue
		}
		hs := make([]holder, 0, len(r.By))
		usable := true
		for i, who := range r.By {
			if r.At[i] <= 0 {
				usable = false // no signed time: the log cannot burst this (combos.md §4)
				break
			}
			hs = append(hs, holder{who: who, at: r.At[i]})
		}
		if !usable {
			continue
		}
		sort.Slice(hs, func(i, j int) bool {
			if hs[i].at != hs[j].at {
				return hs[i].at < hs[j].at
			}
			return hs[i].who < hs[j].who
		})
		for i := 0; i+comboN <= len(hs); i++ {
			if hs[i+comboN-1].at-hs[i].at > comboWindowMs {
				continue
			}
			mine := false
			for j := i; j < i+comboN; j++ {
				if hs[j].who == self {
					mine = true
					break
				}
			}
			if mine && (!found || hs[i+comboN-1].at < best) {
				best, found = hs[i+comboN-1].at, true
			}
		}
	}
	return best, found
}

// FromLog counts every conversation the log holds. The log only keeps events whose author's
// signature verified and which the conversation allowed, so an unsigned or foreign event never
// reaches the counter.
func FromLog(l *convlog.Log, opts Options) []Item {
	c := New(opts)
	metas, err := l.Conversations()
	if err != nil {
		return c.Items()
	}
	for _, m := range metas {
		conv, ok := convOfMeta(m)
		if !ok {
			continue
		}
		var msgs []convlog.Message
		l.WalkMessages(conv, func(msg convlog.Message) bool {
			msgs = append(msgs, msg)
			return true
		})
		c.Conversation(msgs)
	}
	return c.Items()
}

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
