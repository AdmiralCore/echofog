package main

// SetWindowOpen tells the node whether the window is shown. The window calls it when its visibility
// changes and when it gets the focus.
func (a *App) SetWindowOpen(open bool) {
	if nodeAPI := a.getAPI(); nodeAPI != nil {
		nodeAPI.SetWindowOpen(open)
	}
}
