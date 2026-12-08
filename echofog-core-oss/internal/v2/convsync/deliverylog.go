package convsync

import (
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
)

// dlSync writes a request or an answer of a comparison of logs: which space, how many events, how
// large and with whom. dir is "out" or "in".
func dlSync(dir string, node [32]byte, m *convlog.Sync, size int) {
	attrs := []any{"dir", dir, "with", chat.ShortID(node[:]), "bytes", size}
	var conv []byte
	switch {
	case m.GetHello() != nil:
		attrs = append(attrs, "type", "hello", "spaces", len(m.GetHello().GetItems()))
		if items := m.GetHello().GetItems(); len(items) == 1 {
			conv = items[0].GetConv()
		}
	case m.GetWant() != nil:
		attrs, conv = append(attrs, "type", "want"), m.GetWant().GetConv()
	case m.GetIhave() != nil:
		attrs, conv = append(attrs, "type", "ihave"), m.GetIhave().GetConv()
	case m.GetEvents() != nil:
		attrs, conv = append(attrs, "type", "events", "events", len(m.GetEvents().GetEvents()), "more", m.GetEvents().GetMore()), m.GetEvents().GetConv()
	}
	if conv != nil {
		attrs = append(attrs, "space", chat.ShortID(conv))
	}
	chat.Journal(nil, "sync", attrs...)
}
