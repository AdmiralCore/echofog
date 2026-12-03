package app

// GroupTimeoutUntil is until when this node's account may not write in a group (unix seconds; 0: no timeout runs).
func (a *App) GroupTimeoutUntil(id string) (int64, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return 0, err
	}
	l := cv.Log()
	return l.TimeoutOf(c, l.Self()), nil
}
