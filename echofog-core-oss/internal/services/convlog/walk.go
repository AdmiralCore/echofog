package convlog

import (
	"encoding/json"
)

// WalkMessages calls fn for every message view of c, thread comments included. Only events the log
// accepted have a view, so an event from a stranger, a forged one or an unsigned imported line is
// never handed out. The order is unspecified; fn returning false stops the walk.
func (l *Log) WalkMessages(c Conv, fn func(Message) bool) {
	if fn == nil {
		return
	}
	l.views.RLock()
	defer l.views.RUnlock()
	bc := l.bc(c.ID)
	entries, err := l.st.FindValues(bs(pfxView+bc+"/"), 0)
	if err != nil {
		return
	}
	for _, e := range entries {
		var v View
		if json.Unmarshal(e.Value, &v) != nil || v.ID == "" {
			continue
		}
		if !fn(v.Render(c.ID.String(), l.selfHex)) {
			return
		}
	}
}
