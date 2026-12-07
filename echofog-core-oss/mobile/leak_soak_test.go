package mobile

import (
	"fmt"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/soaktest"
)

// A day of the phone's bridge: the page lists the chats, opens one, reads, writes, marks it read,
// deletes, lists the transfers, and the events of all that go out. Run by name: go test -run LeakSoak.
func TestLeakSoakBridge(t *testing.T) {
	soaktest.Only(t)
	_, hostHex, _, _, _ := pairForFiles(t)
	ref := map[string]string{"kind": "dm", "id": hostHex}
	sent, deleted, opened := 0, 0, 0
	soaktest.Day(t, func(h int) {
		// the page is opened and closed: it reads everything it shows
		for range 10 {
			must[[]rowView](t, "ChatList")
			must[pageView](t, "ChatHistory", ref, "", 50)
			must[[]map[string]any](t, "ListFileTransfers", "")
			opened++
		}
		for i := range 8 {
			m := must[msgView](t, "ChatSend", ref, map[string]string{"text": fmt.Sprintf("hour %d message %d", h, i)})
			sent++
			must[any](t, "ChatMarkRead", ref, m.ID)
			if i%4 == 3 {
				must[any](t, "ChatDelete", ref, m.ID)
				deleted++
			}
		}
	},
		// the stores of the phone and of the node it talks to: tables and block cache
		"github.com/dgraph-io/")
	t.Logf("done: %d openings, %d messages, %d deleted", opened, sent, deleted)
}
