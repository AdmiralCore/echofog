package store

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dgraph-io/badger/v4"
)

// compactionLogEvery spaces the lines about a failing compaction: badger retries it many times a
// second for as long as the fault lasts.
const compactionLogEvery = time.Minute

// compactionFailed is how badger starts the warning about a compaction it gave up.
const compactionFailed = "While running doCompact"

// plainCause is a cause that can carry nothing of the profile: no digits, so no keys in any dump
// form, and no separators of a path.
var plainCause = regexp.MustCompile(`^[A-Za-z ,'.()-]{1,80}$`)

// engineFailureLog is badger's logger. Only a failed compaction reaches the log, as one line with
// the cause: the engine's own text also dumps key ranges and file paths.
type engineFailureLog struct {
	log *slog.Logger

	mu     sync.Mutex
	logged time.Time
}

// newEngineFailureLog returns nil, which silences the engine, when there is no log to write to.
func newEngineFailureLog(log *slog.Logger) badger.Logger {
	if log == nil {
		return nil
	}
	return &engineFailureLog{log: log}
}

func (e *engineFailureLog) Warningf(format string, args ...any) {
	if !strings.HasPrefix(format, compactionFailed) {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.logged.IsZero() && time.Since(e.logged) < compactionLogEvery {
		return
	}
	e.logged = time.Now()
	e.log.Error("store: compaction failed, the old tables are kept and it will be tried again",
		"cause", failureCause(fmt.Sprintf(format, args...)))
}

func (e *engineFailureLog) Errorf(string, ...any) {}
func (e *engineFailureLog) Infof(string, ...any)  {}
func (e *engineFailureLog) Debugf(string, ...any) {}

// failureCause picks the system's reason out of the engine's text, which nests it as
// "... err: <what> <path>: <reason>" followed by further lines.
func failureCause(text string) string {
	if i := strings.LastIndex(text, " err: "); i >= 0 {
		text = text[i+len(" err: "):]
	}
	text, _, _ = strings.Cut(strings.TrimSpace(text), "\n")
	if i := strings.LastIndex(text, ": "); i >= 0 {
		text = text[i+len(": "):]
	}
	if !plainCause.MatchString(text) {
		return "unrecognised"
	}
	return text
}
