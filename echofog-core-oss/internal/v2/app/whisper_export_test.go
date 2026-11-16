package app

// ForgetModeratorHeard makes the node forget that a moderator has told the room's state, as a node that has just
// entered a call has not heard it (vwhisper.md §10).
func (a *App) ForgetModeratorHeard(callID string) {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	if _, g := a.callByID(callID); g != nil {
		g.heardMod = false
	}
}
