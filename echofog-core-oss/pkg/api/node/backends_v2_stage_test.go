package node

import (
	"encoding/base64"
	"encoding/hex"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

func hx(b byte) string { d := dev32(b); return hex.EncodeToString(d[:]) }

func dev32(b byte) [32]byte {
	var d [32]byte
	for i := range d {
		d[i] = b
	}
	return d
}

// The screen's members are call peers in hex; the roster carries them in base64url: the DTO converts, and names the devices of an account.
func TestStageReachesTheScreenInTheFormOfItsMembers(t *testing.T) {
	d := dev32(7)
	v := app.StageView{Mode: "stage", Epoch: 3, Speakers: []string{base64.RawURLEncoding.EncodeToString(d[:]), "not-a-peer"}, Host: true, Speaker: true,
		Hands:   []string{hx(1)},
		Without: []string{hx(2)}, Unsigned: true,
		Devices: map[string][]string{hx(1): {hx(1), hx(9)}}}
	got := stageDTO(v)
	if got.Mode != "stage" || got.Epoch != 3 || !got.Host || !got.Speaker || !got.Unsigned {
		t.Fatalf("%+v", got)
	}
	if len(got.Speakers) != 1 || got.Speakers[0] != hex.EncodeToString(d[:]) {
		t.Fatalf("speakers %v: want the one well-formed peer in hex", got.Speakers)
	}
	if len(got.Hands) != 1 || got.Hands[0].Account != hx(1) || len(got.Hands[0].Devices) != 2 {
		t.Fatalf("hands %+v", got.Hands)
	}
	if len(got.Without) != 1 || got.Without[0].Account != hx(2) {
		t.Fatalf("without %+v", got.Without)
	}
}

// The events of a stage reach the screen: the mode, the epoch, the speakers (hex) and a hand.
func TestStageEventsReachTheScreen(t *testing.T) {
	d := dev32(5)
	ev := stageGroupEvent(app.GroupEvent{Kind: "callstage", Group: "g", Room: "r", CallID: "c", Phase: "roster", Mode: "stage", Epoch: 4, Speakers: []string{base64.RawURLEncoding.EncodeToString(d[:])}})
	if ev.Mode != "stage" || ev.Epoch != 4 || len(ev.Speakers) != 1 || ev.Speakers[0] != hex.EncodeToString(d[:]) {
		t.Fatalf("%+v", ev)
	}
	h := stageGroupEvent(app.GroupEvent{Kind: "callhand", From: "abc", Up: true})
	if !h.Up || h.From != "abc" {
		t.Fatalf("%+v", h)
	}
	y := stageGroupEvent(app.GroupEvent{Kind: "callyou", Group: "g", Room: "r", CallID: "c", Phase: "given"})
	if y.Kind != "callyou" || y.Phase != "given" || y.GroupID != "g" {
		t.Fatalf("%+v", y)
	}
	if !stageEventKind("callyou") {
		t.Fatal("the member whose state changed is told")
	}
	if !stageEventKind("callstage") || !stageEventKind("callhand") || stageEventKind("callx") {
		t.Fatal("the kinds the screen is told of")
	}
}
