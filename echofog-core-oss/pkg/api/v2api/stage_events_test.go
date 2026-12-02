package v2api

import (
	"encoding/base64"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

// the events of a stage go to the screen through the one handler of the group events; the others are as they were
func TestTheGroupEventHandlerTellsTheScreenOfAStage(t *testing.T) {
	var got []GroupEvent
	h := (&MsgBackend{}).groupEventHandler(func(e GroupEvent) { got = append(got, e) })
	d := dev32(5)
	h(app.GroupEvent{Kind: "callstage", Group: "g", Room: "r", CallID: "c", Mode: "stage", Epoch: 3, Speakers: []string{base64.RawURLEncoding.EncodeToString(d[:])}})
	h(app.GroupEvent{Kind: "callhand", Group: "g", From: "abc", Up: true})
	h(app.GroupEvent{Kind: "callyou", Group: "g", Phase: "given"})
	h(app.GroupEvent{Kind: "callwhatever", Group: "g"})
	h(app.GroupEvent{Kind: "calldice", Group: "g", Title: "T", Phase: "open"})
	require.Len(t, got, 4, "three stage events and the one that was there before; an unknown kind is not told")
	assert.Equal(t, "callstage", got[0].Kind)
	assert.Equal(t, []string{hx(5)}, got[0].Speakers)
	assert.True(t, got[1].Up)
	assert.Equal(t, "given", got[2].Phase)
	assert.Equal(t, "calldice", got[3].Kind, "the other kinds still pass")
}
