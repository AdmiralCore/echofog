package app

// WatchForTest hears of the states as the window does: each with its reason.
func (s *ChatStates) WatchForTest(fn func(event, state, why string)) {
	s.listen(func(_ [32]byte, event, state string) {
		s.mu.Lock()
		why := s.why[event]
		s.mu.Unlock()
		fn(event, state, why)
	})
}

// SentStateForTest notes a letter as the sending does: it is saved.
func (s *ChatStates) SentStateForTest(msg [16]byte, event string) { s.sent(msg, [32]byte{1}, event) }
