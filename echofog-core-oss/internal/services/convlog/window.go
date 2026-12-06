package convlog

import (
	"bytes"
	"sort"

	"github.com/echofog/echofog-core/pkg/api/types"
)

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
// without those at or below the number the asker holds of their author (have). It is what a device of the account
// that was just added is handed of a direct chat.
func (l *Log) Window(c Conv, sinceMs int64, max int, have map[types.PeerID]uint64) []WindowEvent {
	l.mu.Lock()
	bc := l.bc(c.ID)
	entries, err := l.st.FindValues(bs(pfxEvent+bc+"/"), 0)
	l.mu.Unlock()
	if err != nil {
		return nil
	}
	type found struct {
		WindowEvent
		author types.PeerID
		seq    uint64
	}
	all := make([]found, 0, len(entries))
	for _, en := range entries {
		e, id, err := Decode(en.Value)
		if err != nil || e.TsMs < sinceMs {
			continue
		}
		all = append(all, found{WindowEvent{en.Value, e.Lamport, id}, AuthorID(e), e.Seq})
	}
	sort.Slice(all, func(i, j int) bool { return all[j].After(all[i].Lamport, all[i].ID) })
	all = all[len(all)-min(max, len(all)):]
	out := make([]WindowEvent, 0, len(all))
	for _, f := range all {
		if f.seq > have[f.author] {
			out = append(out, f.WindowEvent)
		}
	}
	return out
}
