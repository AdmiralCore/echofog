package main

import (
	"testing"

	dto "github.com/echofog/echofog-core/pkg/dto"
	"github.com/stretchr/testify/assert"
)

// WIRE-CHAT-NOTIFY-1c: BanContact and ResetEncryptionSession act only on the user's own contacts; an unknown ID
// is refused before the node is asked.
func TestWireNotify_OnlyOwnContactsAreBannedOrReset(t *testing.T) {
	mine := []dto.ContactDTO{{PeerID: "p1"}, {PeerID: "p2"}}
	assert.True(t, ownContact(mine, "p2"))
	assert.False(t, ownContact(mine, "stranger"), "not a contact: refused")
	assert.False(t, ownContact(nil, "p1"), "no contacts: refused")
	assert.False(t, ownContact(mine, ""), "no ID: refused")
}
