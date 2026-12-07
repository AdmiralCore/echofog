package convlog

import (
	"encoding/json"
	"sort"
	"strings"
)

// Reg is one last-writer-wins register: the operation with the greatest (L, A, S) wins, the same
// on every device whatever order the operations arrived in.
type Reg struct {
	L    uint64 `json:"l"`            // Lamport clock of the operation
	A    string `json:"a"`            // its author (peer id hex)
	N    string `json:"n,omitempty"`  // its author's lane (hex)
	S    uint64 `json:"s"`            // its author's sequence number
	TS   int64  `json:"t"`            // its author's clock, ms (display)
	On   bool   `json:"on,omitempty"` // reactions and pins: set or cleared
	Text string `json:"x,omitempty"`  // edits: the new text
	Mod  bool   `json:"m,omitempty"`  // deletes: by a moderator rather than the author
}

func (r Reg) after(o Reg) bool {
	if r.L != o.L {
		return r.L > o.L
	}
	if r.A != o.A {
		return r.A > o.A
	}
	if r.N != o.N {
		return r.N > o.N
	}
	return r.S > o.S
}

// evRef points at an event in the log: the writer (lane.go) and sequence number.
type evRef struct {
	A string `json:"a"`
	S uint64 `json:"s"`
}

// View is the state of one message: the message itself once it has arrived, merged with every
// operation on it. Operations that come before the message are kept on a stub (Present false).
type View struct {
	ID      string `json:"id"`
	Present bool   `json:"present"`
	Legacy  bool   `json:"legacy,omitempty"` // imported from the old storage, not synced

	Author string `json:"author,omitempty"` // peer id hex
	Seq    uint64 `json:"seq,omitempty"`
	Lane   string `json:"lane,omitempty"` // the lane Seq counts in (hex)
	// Aside holds the newest edit, vote or reaction of a lane where another lane of the same author holds the register
	// shown: it is what a later one of that lane replaces (lane.go).
	Aside    map[string]Reg `json:"aside,omitempty"`
	Lamport  uint64         `json:"lamport,omitempty"`
	TS       int64          `json:"ts,omitempty"` // ms
	Text     string         `json:"text,omitempty"`
	Type     uint32         `json:"type,omitempty"`
	Metadata string         `json:"meta,omitempty"`
	ReplyTo  string         `json:"reply_to,omitempty"`
	Thread   string         `json:"thread,omitempty"`
	Channel  string         `json:"channel,omitempty"`  // a group's channel ("" the main one)
	Withheld bool           `json:"withheld,omitempty"` // arrived without its body and no delete explains it
	// Mentions are the peer ids (hex) the message names, MentionsAll that it names everybody.
	Mentions    []string `json:"mentions,omitempty"`
	MentionsAll bool     `json:"mentions_all,omitempty"`

	// Edits keeps each editor's latest edit; only the author's counts (see Render), but the author
	// is not known while this is a stub.
	Edits map[string]Reg `json:"edits,omitempty"`
	// EditRefs are the edit events on this message, to strip when it is deleted.
	EditRefs []evRef `json:"edit_refs,omitempty"`
	// Deletes keeps who deleted the message.
	Deletes map[string]Reg `json:"deletes,omitempty"`
	// Reacts: emoji -> reactor (peer id hex) -> state.
	Reacts map[string]map[string]Reg `json:"reacts,omitempty"`
	// Poll is the poll the message carries; Votes keeps each member's latest vote (Reg.Text = the indices), Closes who
	// closed it (only the author's counts). See poll.go.
	Poll   *PollDef       `json:"poll,omitempty"`
	Votes  map[string]Reg `json:"votes,omitempty"`
	Closes map[string]Reg `json:"closes,omitempty"`
	// Pin is the conversation-wide pin state of this message.
	Pin *Reg `json:"pin,omitempty"`

	Replies     int   `json:"replies,omitempty"`       // messages in its thread
	LastReplyTS int64 `json:"last_reply_ts,omitempty"` // ms
	// ThreadTitles are the names given to the thread under the message, the newest of each writer; those written
	// with a moderator's right apart (Mod). A name may come before its message, so whose counts is decided when shown.
	ThreadTitles map[string]Reg `json:"thread_titles,omitempty"`
	// ThreadTitle is the name in a view stored before ThreadTitles; it was checked when taken.
	ThreadTitle *Reg `json:"thread_title,omitempty"`
	Stripped    bool `json:"stripped,omitempty"` // its event no longer carries the body
	// Att is the file the message carries (T11.3e).
	Att *AttView `json:"att,omitempty"`
	// Silent marks a service message (the media of the group's look): it counts nowhere.
	Silent bool `json:"silent,omitempty"`
	// GoneFile is the ID of the file a deleted message carried, kept when its body goes (SEC-REST-1); views written
	// before it lack it and name no file.
	GoneFile string `json:"gf,omitempty"`
}

// fileID is the ID of the file the message carries: an attachment, or a file named in its metadata.
func (v *View) fileID() string {
	if v.Att != nil {
		return v.Att.Fid
	}
	if f := fileOf(v.Type, v.Text, v.Metadata); f != nil {
		return f.ID
	}
	return ""
}

// AttView is a message's attachment as the view keeps it (hex ids).
type AttView struct {
	Fid  string `json:"fid"`
	Size uint64 `json:"size"`
	Root string `json:"root"`
	Name string `json:"name"`
	Mime string `json:"mime,omitempty"`
}

// deleted reports whether the message is gone for everyone: deleted by its author, or by a
// moderator.
func (v *View) deleted() (bool, string) {
	if !v.Present {
		return false, ""
	}
	if r, ok := v.Deletes[v.Author]; ok {
		return true, r.A
	}
	best := ""
	var bestReg Reg
	for who, r := range v.Deletes {
		if r.Mod && (best == "" || r.after(bestReg)) {
			best, bestReg = who, r
		}
	}
	return best != "", best
}

// edit returns the author's latest edit.
func (v *View) edit() (Reg, bool) {
	if !v.Present {
		return Reg{}, false
	}
	r, ok := v.Edits[v.Author]
	return r, ok
}

func (v *View) applyEdit(r Reg, ref evRef) {
	if v.Edits == nil {
		v.Edits = map[string]Reg{}
	}
	if cur, ok := v.Edits[r.A]; !ok || r.after(cur) {
		v.Edits[r.A] = r
	}
	_ = ref // the newest edit of each author is in Edits: that is what a deletion strips
}

func (v *View) applyDelete(r Reg) {
	if v.Deletes == nil {
		v.Deletes = map[string]Reg{}
	}
	if cur, ok := v.Deletes[r.A]; !ok || r.after(cur) {
		v.Deletes[r.A] = r
	}
}

func (v *View) applyReact(emoji string, r Reg) {
	if v.Reacts == nil {
		v.Reacts = map[string]map[string]Reg{}
	}
	m := v.Reacts[emoji]
	if m == nil {
		m = map[string]Reg{}
		v.Reacts[emoji] = m
	}
	if cur, ok := m[r.A]; !ok || r.after(cur) {
		m[r.A] = r
	}
}

// applyPin reports whether the pin state changed.
func (v *View) applyPin(r Reg) bool {
	if v.Pin == nil || r.after(*v.Pin) {
		changed := v.Pin == nil || v.Pin.On != r.On
		v.Pin = &r
		return changed
	}
	return false
}

// Reaction is one emoji on a message and who set it.
type Reaction struct {
	Emoji string   `json:"emoji"`
	Count int      `json:"count"`
	By    []string `json:"by"` // peer ids hex
	Mine  bool     `json:"mine"`
	// At is the author's clock (ms) of each reaction, in the same order as By. It is the time a
	// combo is counted from (docs/protocol/v2/combos.md); it is a view of the signed react event
	// and is not sent anywhere.
	At []int64 `json:"at,omitempty"`
}

// Message is what the app shows for one message: the view with every operation resolved.
type Message struct {
	ID     string `json:"id"`
	Conv   string `json:"conv"`
	Author string `json:"author"`
	Mine   bool   `json:"mine"`
	// Reason is why a letter of mine still waits, in the words of the chat service.
	Reason      string     `json:"reason,omitempty"`
	TS          int64      `json:"ts"` // ms
	Lamport     uint64     `json:"lamport"`
	Type        uint32     `json:"type"`
	Text        string     `json:"text"`
	Metadata    string     `json:"metadata,omitempty"`
	ReplyTo     string     `json:"replyTo,omitempty"`
	Thread      string     `json:"thread,omitempty"`
	Channel     string     `json:"channel,omitempty"`
	Edited      bool       `json:"edited"`
	EditedAt    int64      `json:"editedAt,omitempty"`
	Deleted     bool       `json:"deleted"`
	DeletedBy   string     `json:"deletedBy,omitempty"`
	Withheld    bool       `json:"withheld,omitempty"`
	Silent      bool       `json:"silent,omitempty"` // service message (media of the group's look): counts nowhere
	Pinned      bool       `json:"pinned"`
	PinnedBy    string     `json:"pinnedBy,omitempty"`
	PinnedAt    int64      `json:"pinnedAt,omitempty"`
	Reactions   []Reaction `json:"reactions"`
	Replies     int        `json:"replies"`
	LastReplyAt int64      `json:"lastReplyAt,omitempty"`
	ThreadTitle string     `json:"threadTitle,omitempty"`
	Legacy      bool       `json:"legacy,omitempty"`
	// Mentions are the peer ids (hex) the message names; MentionsAll that it names everybody;
	// Mentioned that it names me (by id, or everybody) and is not mine.
	Mentions    []string `json:"mentions,omitempty"`
	MentionsAll bool     `json:"mentionsAll,omitempty"`
	Mentioned   bool     `json:"mentioned,omitempty"`
	// State is the delivery state of my own message (keys, offline, relayed, sent, delivered),
	// filled in by the caller from the outbox.
	State string `json:"state,omitempty"`

	// Kind is what the message is: "text", "file", "call" (an invitation to a call) or "system"
	// (a line the app wrote itself).
	Kind string `json:"kind"`
	// File is the file a file message offers (nil for any other kind, and once deleted).
	File *FileRef `json:"file,omitempty"`
	// Poll is the poll the message carries, with its totals (nil for any other message).
	Poll *PollView `json:"poll,omitempty"`
	// Can is what I may do with the message, filled in by the caller.
	Can MsgCan `json:"can"`
}

// FileRef is a file a message offers: the transfer to fetch it by, its name, size and type.
type FileRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	// Root is the Merkle root of the file as a group event names it (hex); empty for a file of the old kind.
	Root string `json:"root,omitempty"`
	Mime string `json:"mime,omitempty"`
	// Thumb is a picture's thumbnail (base64 JPEG, sent with the offer), W and H its size.
	Thumb string `json:"thumb,omitempty"`
	W     int    `json:"w,omitempty"`
	H     int    `json:"h,omitempty"`
}

// maxThumb bounds a thumbnail read from a message (the sender makes them about 6 KB).
const maxThumb = 16 << 10

// MsgCan is what I may do with one message.
type MsgCan struct {
	Edit   bool `json:"edit"`
	Delete bool `json:"delete"`
	Pin    bool `json:"pin"`
	React  bool `json:"react"`
	Reply  bool `json:"reply"`
}

// Message types the view tells apart (as messenger.PersonalMessageTypeProto).
const msgTypeFile uint32 = 4

// CallInvitePrefix starts the text of an invitation to a call.
const CallInvitePrefix = "fogcall://"

// fileOf reads the file a message offers from its metadata: a group file ({"group_file": ...}) or
// a direct one ({"file_name", "file_size", "mime_type", "custom": {"fid"}}).
func fileOf(typ uint32, text, metadata string) *FileRef {
	var meta struct {
		GroupFile *struct {
			ID    string      `json:"id"`
			Name  string      `json:"name"`
			Size  json.Number `json:"size"`
			Mime  string      `json:"mime"`
			Thumb string      `json:"thumb"`
			TW    int         `json:"tw"`
			TH    int         `json:"th"`
		} `json:"group_file"`
		FileName string      `json:"file_name"`
		FileSize json.Number `json:"file_size"`
		MimeType string      `json:"mime_type"`
		Custom   struct {
			FID   string `json:"fid"`
			Thumb string `json:"thumb"`
			TW    int    `json:"tw"`
			TH    int    `json:"th"`
		} `json:"custom"`
	}
	if metadata != "" {
		_ = json.Unmarshal([]byte(metadata), &meta)
	}
	if g := meta.GroupFile; g != nil {
		n, _ := g.Size.Int64()
		return withThumb(&FileRef{ID: g.ID, Name: g.Name, Size: n, Mime: g.Mime}, g.Thumb, g.TW, g.TH)
	}
	if typ != msgTypeFile {
		return nil
	}
	name := meta.FileName
	if name == "" {
		name = text
	}
	n, _ := meta.FileSize.Int64()
	return withThumb(&FileRef{ID: meta.Custom.FID, Name: name, Size: n, Mime: meta.MimeType}, meta.Custom.Thumb, meta.Custom.TW, meta.Custom.TH)
}

func withThumb(f *FileRef, thumb string, w, h int) *FileRef {
	if thumb != "" && len(thumb) <= maxThumb && w > 0 && h > 0 && w <= 512 && h <= 512 {
		f.Thumb, f.W, f.H = thumb, w, h
	}
	return f
}

// Render resolves the view for display; self is my peer id hex.
func (v *View) Render(conv, self string) Message {
	m := Message{
		ID: v.ID, Conv: conv, Author: v.Author, Mine: v.Author == self && self != "",
		TS: v.TS, Lamport: v.Lamport, Type: v.Type, Text: v.Text, Metadata: v.Metadata,
		ReplyTo: v.ReplyTo, Thread: v.Thread, Channel: v.Channel, Replies: v.Replies, LastReplyAt: v.LastReplyTS,
		Legacy: v.Legacy, Withheld: v.Withheld, Silent: v.Silent, Reactions: []Reaction{},
	}
	m.ThreadTitle = v.threadTitle()
	m.Mentions, m.MentionsAll, m.Mentioned = v.Mentions, v.MentionsAll, !m.Mine && v.names(self)
	m.Kind = "text"
	switch {
	case v.Type == MsgTypeSystem:
		m.Kind = "system"
	case strings.HasPrefix(v.Text, CallInvitePrefix):
		m.Kind = "call"
	case v.Att != nil:
		m.Kind, m.File = "file", &FileRef{ID: v.Att.Fid, Name: v.Att.Name, Size: int64(v.Att.Size), Mime: v.Att.Mime, Root: v.Att.Root}
	default:
		if f := fileOf(v.Type, v.Text, v.Metadata); f != nil {
			m.Kind, m.File = "file", f
		}
	}
	if del, by := v.deleted(); del {
		m.Deleted, m.DeletedBy = true, by
		m.Text, m.Metadata, m.Withheld, m.File = "", "", false, nil
		m.Mentions, m.MentionsAll, m.Mentioned = nil, false, false
	} else if e, ok := v.edit(); ok {
		m.Text, m.Edited, m.EditedAt = e.Text, true, e.TS
	}
	if v.Poll != nil && !m.Deleted {
		m.Kind, m.Poll = "poll", v.pollView(self)
		m.Text, m.Edited, m.EditedAt = v.Poll.Question, false, 0
	}
	if v.Pin != nil && v.Pin.On && !m.Deleted {
		m.Pinned, m.PinnedBy, m.PinnedAt = true, v.Pin.A, v.Pin.TS
	}
	if !m.Deleted {
		emojis := make([]string, 0, len(v.Reacts))
		for e := range v.Reacts {
			emojis = append(emojis, e)
		}
		sort.Strings(emojis)
		for _, e := range emojis {
			r := Reaction{Emoji: e}
			type holder struct {
				who string
				at  int64
			}
			holders := make([]holder, 0, len(v.Reacts[e]))
			for who, reg := range v.Reacts[e] {
				if reg.On {
					holders = append(holders, holder{who: who, at: reg.TS})
				}
			}
			if len(holders) == 0 {
				continue
			}
			sort.Slice(holders, func(i, j int) bool { return holders[i].who < holders[j].who })
			for _, h := range holders {
				r.By = append(r.By, h.who)
				r.At = append(r.At, h.at)
				if h.who == self {
					r.Mine = true
				}
			}
			r.Count = len(r.By)
			m.Reactions = append(m.Reactions, r)
		}
	}
	return m
}
