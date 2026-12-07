package convlog

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"sort"

	"google.golang.org/protobuf/proto"
)

// Channels of a group. A group (a space) is one log; its channels are named parts of it: a message
// says in Event.ext which channel it is in, and channel events (kind CHANNEL) create, rename and
// remove them. Membership, rights and sync stay those of the group's one log, so a channel needs no
// keys, no sync and no roster of its own. A voice room is a channel the app joins as a call. The
// main channel has the empty id and is every message without a channel (all the history from
// before channels). Its settings (name, topic, read-only, slow mode, the channel the group opens on)
// are the channel entry with the empty id. A category is an entry of its own that channels name as
// their parent: a heading for text channels and voice rooms alike.

// KindChannel creates, renames or removes a channel (body ChannelBody).
const KindChannel uint32 = 7

const (
	maxChannelID    = 32
	maxChannelName  = 64
	maxChannelTopic = 256
	maxChannels     = 200
	maxSlowSecs     = 6 * 60 * 60
)

// Channel is one channel of a group as the app shows it.
type Channel struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Voice    bool   `json:"voice"`
	Removed  bool   `json:"removed,omitempty"`
	Topic    string `json:"topic,omitempty"`
	ReadOnly bool   `json:"readOnly,omitempty"` // only those who may manage the group write in it
	// Broadcast is a read-only text channel with a feed look (docs/protocol/v2/broadcast-channel.md): ReadOnly always goes with it
	Broadcast bool   `json:"broadcast,omitempty"`
	Position  int32  `json:"position"`           // the order among channels of its kind
	Parent    string `json:"parent,omitempty"`   // the category it is in
	Category  bool   `json:"category,omitempty"` // a category, not a channel
	SlowSecs  uint32 `json:"slowSecs,omitempty"` // slow mode: seconds between a member's messages
	Open      string `json:"open,omitempty"`     // the main entry: the channel the group opens on
	// Overrides are what roles may do here otherwise than in the group (overrides.go)
	Overrides []Override `json:"overrides,omitempty"`
	Reg       Reg        `json:"reg"`     // the last write that set it
	Created   uint64     `json:"created"` // the clock of its earliest write: ties in order
}

// ChannelSpec is a channel as a manager wants it.
type ChannelSpec struct {
	ID, Name, Topic, Parent, Open     string
	Voice, ReadOnly, Remove, Category bool
	Broadcast                         bool // implies ReadOnly; a text channel only
	Position                          int32
	SlowSecs                          uint32
	Overrides                         []Override
}

// validChannel: a channel entry is well formed. The main one (id "") is no voice room and no
// category and does not go (it may sit in a category); a category is in none and is no voice room.
func validChannel(id, name, topic, parent, open string, voice, removed, category bool, slow uint32) bool {
	if len(name) > maxChannelName || !validText(name) || len(topic) > maxChannelTopic || !validText(topic) ||
		slow > maxSlowSecs || parent != "" && (!validChannelID(parent) || parent == id) || open != "" && !validChannelID(open) {
		return false
	}
	if id == "" {
		return !voice && !removed && !category
	}
	if open != "" || category && (voice || parent != "") {
		return false
	}
	return validChannelID(id) && (name != "" || removed)
}

// ChanStat is where a channel's history ends and where its reader is.
type ChanStat struct {
	LastID         string   `json:"last_id,omitempty"`
	LastLamport    uint64   `json:"last_lamport,omitempty"`
	LastTS         int64    `json:"last_ts,omitempty"`
	Unread         int      `json:"unread,omitempty"`
	Mentions       int      `json:"mentions,omitempty"`
	ThreadMentions []uint64 `json:"thread_mentions,omitempty"`
	ReadLamport    uint64   `json:"read_lamport,omitempty"`
}

// ValidChannelID reports whether s can be the id of a channel or a category.
func ValidChannelID(s string) bool { return validChannelID(s) }

func validChannelID(s string) bool {
	if s == "" || len(s) > maxChannelID {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// channelOf is the channel an event is in ("" for the main one, or when its ext is not readable).
func channelOf(e *Event) string {
	if len(e.Ext) == 0 {
		return ""
	}
	var x EventExt
	if proto.Unmarshal(e.Ext, &x) != nil || !validChannelID(x.Channel) {
		return ""
	}
	return x.Channel
}

func extFor(channel string) []byte {
	if channel == "" {
		return nil
	}
	return encodeBody(&EventExt{Channel: channel})
}

func (m *Meta) chan_(id string) *ChanStat {
	if m.Chans == nil {
		m.Chans = map[string]*ChanStat{}
	}
	s := m.Chans[id]
	if s == nil {
		s = &ChanStat{}
		m.Chans[id] = s
	}
	return s
}

// UnreadAll is the unread messages of a conversation in every channel.
func (m *Meta) UnreadAll() int {
	n := m.Unread
	for _, s := range m.Chans {
		n += s.Unread
	}
	return n
}

// MentionsAll is the unread messages that name the reader, in every channel.
func (m *Meta) MentionsAll() int {
	n := m.Mentions
	for _, s := range m.Chans {
		n += s.Mentions
	}
	return n
}

// applyChannel takes a channel event: who may change the group's channels may write it; a change
// of its overrides only as overridesChange allows (actor: the author's role there, if the group's
// membership is on the log).
func (t *txn) applyChannel(e *Event, author string, rights Rights, actor *Role, st *memberState) error {
	if t.c.Kind != KindGroup || !rights.Manage {
		return ErrForbidden
	}
	var b ChannelBody
	if proto.Unmarshal(e.Body, &b) != nil ||
		!validChannel(b.Id, b.Name, b.Topic, b.Parent, b.Open, b.Voice, b.Removed, b.Category, b.SlowSecs) ||
		!validOverrides(b.Overrides) || len(b.Overrides) > 0 && b.Category {
		return ErrBadBody
	}
	k := channelKey(t.bc, b.Id)
	cur, known := t.channel(b.Id)
	if rules := t.l.groupRules(); rules != nil && st != nil && actor != nil &&
		!st.overridesChange(rules, *actor, cur.Overrides, overridesOf(b.Overrides)) {
		return ErrForbidden
	} else if actor == nil && len(b.Overrides) > 0 {
		return ErrForbidden // overrides need the membership on the log: ranks decide who sets them
	}
	if !known {
		if n, err := t.l.st.FindValues(channelPrefix(t.bc), maxChannels+1); err == nil && len(n) >= maxChannels {
			return ErrForbidden
		}
	}
	reg := Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs}
	created := e.Lamport
	if known && cur.Created < created {
		created = cur.Created
	}
	broadcast := b.Broadcast && !b.Voice && !b.Category // a voice room or a category is no broadcast, whatever the flag says
	next := Channel{ID: b.Id, Name: b.Name, Voice: b.Voice, Removed: b.Removed, Topic: b.Topic, ReadOnly: b.ReadOnly || broadcast, Broadcast: broadcast,
		Position: b.Position, Parent: b.Parent, Category: b.Category, SlowSecs: b.SlowSecs, Open: b.Open,
		Overrides: overridesOf(b.Overrides), Reg: reg, Created: created}
	if known && !reg.after(cur.Reg) {
		next = cur // an older write: the channel keeps the newer one, and the earlier creation
		next.Created = created
	} else if b.Name == "" && b.Id != "" {
		next.Name = cur.Name
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	t.put(k, raw)
	if e.Lamport <= t.meta.MaxLamport {
		// a late change of who may write in it (read-only) weighs the messages around it again
		t.meta.Rebuild = true
	}
	return nil
}

// channel is a channel's state as this transaction sees it (written earlier in it, as a rebuild
// does, or stored).
func (t *txn) channel(id string) (Channel, bool) {
	k := channelKey(t.bc, id)
	var cur Channel
	known := false
	if t.l.st.Exists(k) {
		if raw, err := t.l.st.Get(k); err == nil && json.Unmarshal(raw, &cur) == nil {
			known = true
		}
	}
	for _, s := range t.sets {
		if string(s.Key) == string(k) {
			if json.Unmarshal(s.Value, &cur) == nil {
				known = true
			}
		}
	}
	return cur, known
}

// Channels lists a group's channels, oldest first, without the removed ones.
func (l *Log) Channels(c Conv) []Channel {
	l.views.RLock()
	defer l.views.RUnlock()
	bc := l.bc(c.ID)
	entries, err := l.st.FindValues(channelPrefix(bc), 0)
	if err != nil {
		return nil
	}
	out := make([]Channel, 0, len(entries))
	for _, en := range entries {
		var ch Channel
		if json.Unmarshal(en.Value, &ch) == nil && !ch.Removed && ch.ID != "" {
			out = append(out, ch)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Position != out[j].Position {
			return out[i].Position < out[j].Position
		}
		if out[i].Created != out[j].Created {
			return out[i].Created < out[j].Created
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// AppendChannel writes a channel of a group as s says (a new id creates it).
func (l *Log) AppendChannel(c Conv, s ChannelSpec) ([]byte, EventID, error) {
	ov := overridesProto(s.Overrides)
	if !validChannel(s.ID, s.Name, s.Topic, s.Parent, s.Open, s.Voice, s.Remove, s.Category, s.SlowSecs) || !validOverrides(ov) {
		return nil, EventID{}, ErrBadBody
	}
	return l.Append(c, Draft{Kind: KindChannel, Body: encodeBody(&ChannelBody{Id: s.ID, Name: s.Name, Voice: s.Voice,
		Removed: s.Remove, Topic: s.Topic, ReadOnly: s.ReadOnly || s.Broadcast && !s.Voice && !s.Category, Broadcast: s.Broadcast, Position: s.Position, Parent: s.Parent,
		Category: s.Category, SlowSecs: s.SlowSecs, Open: s.Open, Overrides: ov})})
}

// MainChannel is the settings of a group's main channel (zero when nobody set them).
func (l *Log) MainChannel(c Conv) Channel {
	l.views.RLock()
	defer l.views.RUnlock()
	ch, _ := l.storedChannel(l.bc(c.ID), "")
	return ch
}

// storedChannel is a channel's stored entry ("" the main one's), removed ones too.
func (l *Log) storedChannel(bc, id string) (Channel, bool) {
	raw, err := l.st.Get(channelKey(bc, id))
	var ch Channel
	if err != nil || json.Unmarshal(raw, &ch) != nil {
		return Channel{}, false
	}
	return ch, true
}

// ChannelOf is one channel of a group (false: none such, or removed).
func (l *Log) ChannelOf(c Conv, id string) (Channel, bool) {
	for _, ch := range l.Channels(c) {
		if ch.ID == id {
			return ch, true
		}
	}
	return Channel{}, false
}

// AppendMessageIn writes a message to a channel of c ("" for the main one).
func (l *Log) AppendMessageIn(c Conv, channel, text string, typ uint32, metadata string, replyTo, thread EventID) ([]byte, EventID, error) {
	if channel != "" && (c.Kind != KindGroup || !validChannelID(channel)) {
		return nil, EventID{}, ErrBadBody
	}
	if !validText(text) || len(metadata) > MaxTextLen {
		return nil, EventID{}, ErrBadBody
	}
	return l.Append(c, Draft{Kind: KindMsg, ReplyTo: replyTo, Thread: thread, Ext: extFor(channel),
		Body: encodeBody(&MsgBody{Text: text, Type: typ, Metadata: metadata})})
}

// HistoryIn is History for one channel ("" for the main one).
func (l *Log) HistoryIn(c Conv, channel, cursor string, limit int) ([]Message, string, error) {
	if channel == "" {
		return l.History(c, cursor, limit)
	}
	l.views.RLock()
	defer l.views.RUnlock()
	bc := l.bc(c.ID)
	return l.page(bc, c.ID.String(), chanOrderPrefix(bc, channel), cursor, limit)
}

// MarkReadIn is MarkRead for one channel ("" for the main one).
func (l *Log) MarkReadIn(c Conv, channel string, upTo EventID) error {
	if channel == "" {
		return l.MarkRead(c, upTo)
	}
	l.mu.Lock()
	bc := l.bc(c.ID)
	meta := l.loadMeta(bc, c)
	t := l.newTxn(c, bc, meta)
	v := t.view(upTo.String())
	if !v.Present || v.Channel != channel {
		l.mu.Unlock()
		return ErrNotFound
	}
	st := meta.chan_(channel)
	if v.Lamport > st.ReadLamport {
		st.ReadLamport = v.Lamport
	}
	st.Unread, st.Mentions = l.countAbove(chanOrderPrefix(bc, channel), st.ReadLamport, bc, meta.Conv)
	var inThreads int
	inThreads, st.ThreadMentions = aboveRead(st.ThreadMentions, st.ReadLamport)
	st.Mentions += inThreads
	t.views, t.order = map[string]*View{}, nil
	err := t.commit(nil, "")
	ch := &Change{Conv: c, Meta: *meta, Rev: l.nextRev()}
	l.mu.Unlock()
	if err == nil {
		l.notify(ch)
	}
	return err
}

// countAbove counts the messages of others in an order index above the read point.
func (l *Log) countAbove(prefix []byte, read uint64, bc, conv string) (int, int) {
	entries, err := l.st.FindValuesSeek(prefix, prefix, 10000)
	if err != nil {
		return 0, 0
	}
	n, named := 0, 0
	p := len(prefix)
	for _, e := range entries {
		if len(e.Key) < p+8 {
			continue
		}
		if ^binary.BigEndian.Uint64(e.Key[p:p+8]) <= read {
			break
		}
		if m, ok := l.render(bc, conv, string(e.Value)); ok && !m.Mine && !m.Silent {
			n++
			if m.Mentioned {
				named++
			}
		}
	}
	return n, named
}
