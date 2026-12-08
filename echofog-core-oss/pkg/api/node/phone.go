package node

import (
	"context"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The broken telephone game (MSG-FUN-3, docs/protocol/v2/telephone.md). A start and the moves are ordinary chat
// messages sent with ChatSend (the app refuses a move the receivers would drop); this call is the way to read a game:
// it is the receiver's own judgment of the thread under the start, so the screen draws what was counted and nothing else.

// PhoneGameDTO is a game as this device resolves it (see app.PhoneView): the chain so far, how every turn went, whose turn
// is open and for how long, and whether the game is over.
type PhoneGameDTO = app.PhoneView

// phoneApp is the part of the app layer that reads a game. It is not part of v2Messenger, so the fakes of other
// tests need not know it.
type phoneApp interface {
	PhoneGame(ctx context.Context, ref app.ChatRef, game string) (app.PhoneView, error)
}

// PhoneGame resolves the game whose start message has the id game. A message that is not a game (an older client's
// text, a void block, a start in a direct chat or one that does not count) answers an error: the caller shows the text.
func (n *NodeApi) PhoneGame(ref ChatRef, game string) (PhoneGameDTO, error) {
	b, err := n.v2msg()
	if err != nil {
		return PhoneGameDTO{}, err
	}
	pa, ok := b.App().(phoneApp)
	if !ok {
		return PhoneGameDTO{}, ErrV2NotBuilt
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	v, err := pa.PhoneGame(ctx, appRef(ref), game)
	if err != nil {
		return PhoneGameDTO{}, v2Err(err)
	}
	return v, nil
}
