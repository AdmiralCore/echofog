package app

import (
	"context"
	"errors"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// The game "broken telephone" of docs/protocol/v2/telephone.md, on the chat of a group.

var (
	// ErrNotAGame: the message is not the start of a game (or is not one for this receiver).
	ErrNotAGame = errors.New("app: not a game")
	// ErrPhoneBad: a game message that breaks the format or a limit of the spec; it is not sent.
	ErrPhoneBad = errors.New("app: bad game message")
	// ErrPhoneTurn: it is not this account's turn, or the move would not count.
	ErrPhoneTurn = errors.New("app: not your turn in the game")
	// ErrPhoneEarly: the skip of another player's turn before its time is over.
	ErrPhoneEarly = errors.New("app: too early to skip the turn")
)

// PhoneView is a game as this receiver resolves it.
type PhoneView struct {
	chatpb.PhoneState
	Self  string `json:"self"`  // this node's id
	NowMS int64  `json:"nowMs"` // the clock the times of the state are told in
}

// PhoneGame resolves the game whose start has the id game.
func (a *App) PhoneGame(ctx context.Context, ref ChatRef, game string) (PhoneView, error) {
	return PhoneView{}, ErrNotAGame // stub: red tests first
}
