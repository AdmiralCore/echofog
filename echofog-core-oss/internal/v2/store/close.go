package store

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dgraph-io/badger/v4"
)

// defaultCloseTimeout is how long Close waits for the database.
const defaultCloseTimeout = 10 * time.Second

// engineLogEvery spaces the engine errors that reach the log: badger repeats a failing flush every
// second for as long as the process lives.
const engineLogEvery = time.Minute

// Close stops new operations, waits for those under way, brings the logs to disk, stops the
// background work and closes the database. It is idempotent; later operations return ErrClosed.
//
// It returns within CloseTimeout. badger retries a memtable that it cannot write without end (the
// directory is gone, the disk is full, a file is held), and writers then wait inside it, so neither
// can be waited for. Close then logs the step and the last engine error and returns
// ErrCloseTimeout; the caller goes on to end the process. The work continues in the background:
// if the fault goes away it finishes, and if the process ends first, the next Open replays the
// write-ahead log, which was synced before anything was waited for.
func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		s.closing.Store(true)
		close(s.done)

		var step atomic.Value
		step.Store("")
		finished := make(chan error, 1)
		go func() { finished <- s.shutdown(func(name string) { step.Store(name) }) }()

		timer := time.NewTimer(s.closeTimeout)
		defer timer.Stop()
		select {
		case s.closeErr = <-finished:
		case <-timer.C:
			at, cause := step.Load().(string), s.engine.lastError()
			s.closeErr = fmt.Errorf("%w in %s (%s)", ErrCloseTimeout, s.closeTimeout, at)
			log := s.log
			if log == nil {
				log = slog.Default()
			}
			log.Error("store: close did not finish; leaving it to the next start",
				"waited", s.closeTimeout, "step", at, "engine", cause)
		}
	})
	return s.closeErr
}

// shutdown is the close itself, in order: what is already written goes to disk, the writers drain,
// the value log collector stops, the database closes. at names the step for the log.
func (s *Store) shutdown(at func(string)) error {
	at("syncing")
	// an error here is not final: Close below writes everything out and reports its own
	_ = s.db.Sync()

	at("waiting for operations under way")
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()

	at("waiting for the value log collector")
	s.wg.Wait()

	at("syncing")
	syncErr := s.db.Sync()

	at("closing the database")
	if err := s.db.Close(); err != nil {
		return err
	}
	s.markClean()
	if syncErr != nil {
		return fmt.Errorf("store: syncing before close: %w", syncErr)
	}
	return nil
}

// engineLog is badger's logger: errors are kept for the close report and their cause reaches the
// log now and then; a failed compaction has its own line (compaction); the rest is dropped.
type engineLog struct {
	log        *slog.Logger
	compaction badger.Logger // nil without a log

	mu     sync.Mutex
	last   string
	logged time.Time
}

func (e *engineLog) Errorf(format string, args ...any) {
	msg := strings.TrimSpace(fmt.Sprintf(format, args...))
	e.mu.Lock()
	e.last = msg
	say := e.log != nil && time.Since(e.logged) >= engineLogEvery
	if say {
		e.logged = time.Now()
	}
	e.mu.Unlock()
	if say {
		e.log.Warn("store: engine error", "cause", failureCause(msg)) // the text names paths and keys
	}
}

func (e *engineLog) Warningf(format string, args ...any) {
	if e.compaction != nil {
		e.compaction.Warningf(format, args...)
	}
}

func (e *engineLog) Infof(string, ...any)  {}
func (e *engineLog) Debugf(string, ...any) {}

func (e *engineLog) lastError() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.last
}
