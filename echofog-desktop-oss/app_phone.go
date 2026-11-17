package main

import api "github.com/echofog/echofog-core/pkg/api/node"

// The broken telephone game (MSG-FUN-3): a game is made of chat messages sent with ChatSend; this call reads one the way
// this device resolves it.

// PhoneGame is the game whose start message has the id game.
func (a *App) PhoneGame(ref api.ChatRef, game string) (api.PhoneGameDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.PhoneGameDTO{}, errNodeNotStarted
	}
	return n.PhoneGame(ref, game)
}
