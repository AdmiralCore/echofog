package app

// SetWindowOpen says whether the application's window is shown: while it is, the conversation engine
// checks the groups in which something is happening (services.md §11.2). Until the window says so it
// counts as closed.
func (a *App) SetWindowOpen(open bool) {
	if c, ok := a.cfg.Convs.(interface{ SetWindowOpen(bool) }); ok {
		c.SetWindowOpen(open)
	}
}
