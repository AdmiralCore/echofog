package main

import (
	"testing"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/stretchr/testify/assert"
)

// WIRE-CHAT-NOTIFY-1: the window's calls for notifications and the four methods of wiring inventory §5 are wired to
// the node. With no node they answer as the other chat calls do (not started); GetPeers answers empty.
func TestWireNotify_WithoutANodeTheCallsSayNotStarted(t *testing.T) {
	a := &App{}
	ref := api.ChatRef{Kind: "direct", ID: "p1"}

	_, err := a.ChatNotify(ref)
	assert.ErrorIs(t, err, errNodeNotStarted)
	assert.ErrorIs(t, a.SetChatNotify(ref, "all"), errNodeNotStarted)
	_, err = a.ChatMutedUntil(ref)
	assert.ErrorIs(t, err, errNodeNotStarted)
	assert.ErrorIs(t, a.SetChatMutedUntil(ref, 0), errNodeNotStarted)
	assert.ErrorIs(t, a.ChatFollow(ref, "m1", true), errNodeNotStarted)
	_, err = a.ChatFollowing(ref)
	assert.ErrorIs(t, err, errNodeNotStarted)
	_, err = a.GroupVoice("g1", "")
	assert.ErrorIs(t, err, errNodeNotStarted)
	assert.ErrorIs(t, a.BanContact("p1"), errNodeNotStarted)
	assert.ErrorIs(t, a.ResetEncryptionSession("p1"), errNodeNotStarted)
	assert.Empty(t, a.GetPeers())
}
