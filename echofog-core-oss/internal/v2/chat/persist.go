package chat

import "log/slog"

// persistOrLog is persist for the paths that have nobody to answer with the error. What stays in
// memory only is lost by a restart, so a refusal of the store is said.
func (s *Service) persistOrLog(it *item) {
	err := s.persist(it)
	if err == nil {
		return
	}
	log := s.cfg.Log
	if log == nil {
		log = slog.Default()
	}
	log.Warn("chat: an outgoing message not saved", "msg", ShortID(it.ID[:]), "err", err)
}
