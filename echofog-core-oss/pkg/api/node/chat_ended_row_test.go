package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// The chat list row of a space we were removed from says so, so the window can mark it and offer to
// remove it from the list (SPACE-STATE-1d, B1).
func TestAChatRowOfAnEndedSpaceSaysSo(t *testing.T) {
	f := &fakeMsg{}
	f.entries = []app.ConvEntry{{Ref: app.ChatRef{Kind: app.KindGroup, ID: "g1"}, Kind: "group", Name: "Команда"}}
	f.groups = []app.GroupInfo{{ID: "g1", Title: "Команда", Ended: "removed"}}
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2Messenger(f)
	rows, err := api.ChatRows()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Ended != "removed" {
		t.Fatalf("the row of an ended space: %+v, want ended (removed)", rows)
	}
}
