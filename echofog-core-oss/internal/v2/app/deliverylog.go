package app

import (
	"crypto/sha256"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
)

// The calls and voice rooms in the delivery journal (chat/deliverylog.go). The ID of a call is its
// secret: a line holds the start of its hash.

func dlCallID(callID string) string {
	h := sha256.Sum256([]byte(callID))
	return chat.ShortID(h[:])
}

// dlCall writes a line about the call of a group or of one of its voice rooms.
func dlCall(event, group, room, callID string, more ...any) {
	c := convlog.Group(group)
	attrs := []any{"space", chat.ShortID(c.ID[:]), "call", dlCallID(callID)}
	if room != "" {
		h := sha256.Sum256([]byte(room))
		attrs = append(attrs, "room", chat.ShortID(h[:]))
	}
	chat.Journal(nil, event, append(attrs, more...)...)
}
