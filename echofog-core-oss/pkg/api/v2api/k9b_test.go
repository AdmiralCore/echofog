package v2api

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

func TestTheWindowHearsOfAMoveAndOfAnotherRoom(t *testing.T) {
	var got []GroupEvent
	h := (&MsgBackend{}).groupEventHandler(func(e GroupEvent) { got = append(got, e) })
	for _, kind := range []string{"callother", "callmove"} {
		h(app.GroupEvent{Kind: kind, Group: "g", Title: "t", Room: "r", CallID: "c", Coordinator: "d", Count: 3})
	}
	if len(got) != 2 || got[0].Kind != "callother" || got[0].Count != 3 || got[1].Kind != "callmove" || got[1].CallID != "c" || got[1].Room != "r" {
		t.Fatalf("%+v", got)
	}
}

func TestARequestByThePublicLinkIsMarkedInTheList(t *testing.T) {
	id := "11"
	row := (&MsgBackend{}).row(nil, app.ConvEntry{Ref: app.ChatRef{Kind: app.KindDM, ID: id}, Kind: "direct", PeerID: id, Request: true, Asks: true, ByLink: true}, nil)
	if !row.ByLink {
		t.Fatalf("%+v", row)
	}
}
