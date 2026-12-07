package app

// OpenSources is how many outgoing transfers hold their source file open.
func (a *App) OpenSources() (n int) {
	a.fx.mu.Lock()
	defer a.fx.mu.Unlock()
	for _, x := range a.fx.m {
		if s, ok := x.src.(interface{ Open() bool }); ok {
			if s.Open() {
				n++
			}
		} else if x.src != nil {
			n++
		}
	}
	return n
}
