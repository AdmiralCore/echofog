package chat

import "time"

// Waiting are the accounts letters wait for.
func (s *Service) Waiting() map[[32]byte]bool { return nil }

// Talked are the accounts there were letters with lately.
func (s *Service) Talked() map[[32]byte]time.Time { return nil }
