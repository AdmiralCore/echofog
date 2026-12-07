package convlog

import (
	"encoding/hex"
	"sort"

	"google.golang.org/protobuf/proto"
)

// Threads: the comments under a message (thread messages) and the thread's title. A title is a
// THREAD event on the root (last writer wins), by the root's author or a moderator.

// KindThread names the thread under a message (body ThreadBody, target the root).
const KindThread uint32 = 8

const maxThreadTitle = 100

func (t *txn) applyThread(e *Event, author string, rights Rights) error {
	var b ThreadBody
	if proto.Unmarshal(e.Body, &b) != nil || len(b.Title) > maxThreadTitle || !validText(b.Title) {
		return ErrBadBody
	}
	target := hexRef(e.Target)
	v := t.view(target)
	if v.Present && v.Author != author && !rights.Moderate && !rights.Manage {
		return ErrForbidden
	}
	v.applyThreadTitle(Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs, Text: b.Title,
		Mod: rights.Moderate || rights.Manage})
	t.touch(target)
	return nil
}

func (v *View) applyThreadTitle(r Reg) {
	key := r.A
	if r.Mod {
		key = "m:" + r.A
	}
	if v.ThreadTitles == nil {
		v.ThreadTitles = map[string]Reg{}
	}
	if cur, ok := v.ThreadTitles[key]; !ok || r.after(cur) {
		v.ThreadTitles[key] = r
	}
}

// threadTitle is the newest name written by the message's author or with a moderator's right.
func (v *View) threadTitle() string {
	best := v.ThreadTitle
	for _, r := range v.ThreadTitles {
		if (r.Mod || v.Present && r.A == v.Author) && (best == nil || r.after(*best)) {
			best = &r
		}
	}
	if best == nil {
		return ""
	}
	return best.Text
}

// AppendThreadTitle names the thread under root ("" clears the name).
func (l *Log) AppendThreadTitle(c Conv, root EventID, title string) ([]byte, EventID, error) {
	if len(title) > maxThreadTitle || !validText(title) {
		return nil, EventID{}, ErrBadBody
	}
	return l.Append(c, Draft{Kind: KindThread, Target: root, Body: encodeBody(&ThreadBody{Title: title})})
}

// Threads lists the messages of a channel ("" the main one) that have comments, the most recently
// active first; it looks through the newest scan messages of the channel.
func (l *Log) Threads(c Conv, channel string, scan int) []Message {
	l.views.RLock()
	defer l.views.RUnlock()
	bc := l.bc(c.ID)
	prefix := orderPrefix(bc)
	if channel != "" {
		prefix = chanOrderPrefix(bc, channel)
	}
	if scan <= 0 || scan > 5000 {
		scan = 2000
	}
	entries, err := l.st.FindValuesSeek(prefix, prefix, scan)
	if err != nil {
		return nil
	}
	var out []Message
	for _, e := range entries {
		if m, ok := l.render(bc, c.ID.String(), string(e.Value)); ok && m.Replies > 0 && !m.Deleted {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastReplyAt > out[j].LastReplyAt })
	return out
}
