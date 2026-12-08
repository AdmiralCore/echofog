package main

// RevokePublicLink revokes the public link: the next contact link is a new one.
func (a *App) RevokePublicLink() error {
	if n := a.getAPI(); n != nil {
		return n.RevokePublicLink()
	}
	return errNodeNotStarted
}

// GetHidePresence reports the setting "do not show my presence".
func (a *App) GetHidePresence() (bool, error) {
	if n := a.getAPI(); n != nil {
		return n.HidePresence()
	}
	return false, errNodeNotStarted
}

// SetHidePresence sets it.
func (a *App) SetHidePresence(on bool) error {
	if n := a.getAPI(); n != nil {
		return n.SetHidePresence(on)
	}
	return errNodeNotStarted
}
