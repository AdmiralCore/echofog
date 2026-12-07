package app

import (
	"crypto/sha256"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/v2/chat"
)

// CallTag is what a log line holds of a call. The ID of a call is its secret: the line gets the start of the SHA-256 of
// the room the ID gives (calls.go roomOf), which is what the call's own journal knows it by. The delivery journal and the
// window take it from here, so the lines of all three meet. "" of no call.
func CallTag(callID string) string {
	if callID == "" {
		return ""
	}
	room := callID // the ID of a door is its room
	if !door.ValidID(callID) {
		room, _ = call.DeriveRoom(callID)
	}
	h := sha256.Sum256([]byte(room))
	return chat.ShortID(h[:])
}
