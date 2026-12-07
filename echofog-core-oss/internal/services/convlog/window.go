package convlog

import (
	"bytes"
	"encoding/hex"
	"sort"

	"google.golang.org/protobuf/proto"
)

// WriterKey names one chain of events, an author in one lane, as a Have of a version vector does.
func WriterKey(author, lane []byte) string {
	return hex.EncodeToString(author) + hex.EncodeToString(lane)
}

// WindowEvent is an event of Window.
type WindowEvent struct {
	Raw     []byte
	Lamport uint64
	ID      EventID
}

// After says whether e comes after the position (lamport, id) in the order of Window.
func (e WindowEvent) After(lamport uint64, id EventID) bool {
	return e.Lamport > lamport || e.Lamport == lamport && bytes.Compare(e.ID[:], id[:]) > 0
}

// Window is the recent end of a conversation, oldest first: of the events written since sinceMs, the newest max,
// without those at or below the number the asker holds of their writer (have, by WriterKey: each lane of an author
// numbers its own events). It is what a device of the account that was just added is handed of a direct chat.
func (l *Log) Window(c Conv, sinceMs int64, max int, have map[string]uint64) []WindowEvent {
	l.mu.Lock()
	bc := l.bc(c.ID)
	entries, err := l.st.FindValues(bs(pfxEvent+bc+"/"), 0)
	l.mu.Unlock()
	if err != nil {
		return nil
	}
	type found struct {
		WindowEvent
		writer string
		seq    uint64
	}
	all := make([]found, 0, len(entries))
	for _, en := range entries {
		// what is stored was checked when it was taken, and the asker checks it again: the signatures are not
		// verified once more for every batch of a long chat
		e := &Event{}
		if proto.Unmarshal(en.Value, e) != nil || e.TsMs < sinceMs {
			continue
		}
		all = append(all, found{WindowEvent{en.Value, e.Lamport, idOf(e)}, writerOf(e), e.Seq})
	}
	sort.Slice(all, func(i, j int) bool { return all[j].After(all[i].Lamport, all[i].ID) })
	all = all[len(all)-min(max, len(all)):]
	out := make([]WindowEvent, 0, len(all))
	for _, f := range all {
		if f.seq > have[f.writer] {
			out = append(out, f.WindowEvent)
		}
	}
	return out
}
