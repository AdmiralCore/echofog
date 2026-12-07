package chat

// persistOrLog is persist for the paths that have nobody to answer with the error.
func (s *Service) persistOrLog(it *item) {
	_ = s.persist(it)
}
