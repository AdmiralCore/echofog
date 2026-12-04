package app

import (
	"context"

	"github.com/echofog/echofog-core/internal/v2/chat"
)

// roomStored is when the anchor stored the letter an announcement came in.
var roomStored = chat.LetterStored

// roomBeacons repeats the announcements of the live rooms this node is in.
func (a *App) roomBeacons(ctx context.Context) {}
