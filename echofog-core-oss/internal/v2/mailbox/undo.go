package mailbox

import (
	"errors"
	"fmt"
)

// undoLog takes back the writes of an operation that failed half way, the last one first.
type undoLog []func() error

func (u *undoLog) add(what string, undo func() error) {
	*u = append(*u, func() error {
		if err := undo(); err != nil {
			return fmt.Errorf("undo %s: %w", what, err)
		}
		return nil
	})
}

// takeBackLocked runs u after cause. It returns cause alone when all was taken back; otherwise the
// store and the quotas no longer agree, which the log has to say. The caller holds s.mu.
func (s *Server) takeBackLocked(u undoLog, cause error) error {
	errs := []error{cause}
	for i := len(u) - 1; i >= 0; i-- {
		if err := u[i](); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) == 1 {
		return cause
	}
	err := errors.Join(errs...)
	s.log.Error("mailbox: a failed write could not be taken back; quota counters may be off", "err", err)
	return err
}

// drop deletes a record nothing waits for. A refusal leaves it to its store TTL, and is said.
func (s *Server) drop(what string, key []byte) {
	if err := s.cfg.Store.Delete(key); err != nil {
		s.log.Warn("mailbox: delete failed", "left", what, "err", err)
	}
}
