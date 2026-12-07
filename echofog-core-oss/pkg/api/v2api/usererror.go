package v2api

import (
	"context"
	"log/slog"
	"regexp"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// OpTimeout bounds a UI call that dials: joining by a link.
const OpTimeout = 60 * time.Second

// Ctx is the context of a UI call that dials.
func Ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), OpTimeout)
}

// UserError is an error the UI can show as it is: a Russian text in a neutral form that never repeats an
// internal error.
type UserError struct {
	Msg    string
	Screen *app.ErrorScreen // the full-screen error this error has, if any
}

func (e *UserError) Error() string { return e.Msg }

// Err turns an error of the app layer into one the UI can show as it is.
func Err(err error) error {
	if err == nil {
		return nil
	}
	e := &UserError{Msg: app.UserMessage(err)}
	if ErrorCode(e.Msg) == "failed" {
		// the person gets the common words; the log keeps what it was, without addresses, keys and paths
		slog.Warn("api: a failure with no words of its own", "err", scrubbed(err.Error()))
	}
	if sc, ok := app.Screen(err); ok {
		e.Screen = &sc
	}
	return e
}

// ClosedChannel returns a channel that is already closed. A handler that cannot deliver anything yet
// returns it rather than nil: the desktop ranges over these channels, and a nil one would hang that
// goroutine for the whole run.
func ClosedChannel[T any]() <-chan T {
	ch := make(chan T)
	close(ch)
	return ch
}

// what a text of a failure may carry of a person
var (
	// a path goes whole, spaces and all: up to a quote or the ": " that starts what happened to it
	paths = regexp.MustCompile(`(?:[A-Za-z]:|[^\s:"'(=]*)[\\/](?:[^:"\n]|:[^ "\n])*`)
	// addresses of mail and network, keys and IDs
	private = regexp.MustCompile(`[^\s:"']+@[^\s:"']+|\b\d{1,3}(\.\d{1,3}){3}(:\d+)?|\[?(?:(?:[0-9a-fA-F]{0,4}:){2,}[0-9a-fA-F]{1,4}|(?:[0-9a-fA-F]{0,4}:)+:)\]?(:\d+)?|\b[0-9a-fA-F]{12,}\b|[A-Za-z0-9+/_-]{32,}=*`)
	// names of hosts: what was looked up or dialled, and anything with a domain
	asked   = regexp.MustCompile(`((?:lookup|dial (?:tcp|udp)[46]?) )[^\s:"\[…]+`)
	domains = regexp.MustCompile(`(?:[\p{L}\p{N}_-]+\.)+(?:xn--[A-Za-z0-9-]+|\p{L}{2,})(?::\d+)?`)
)

func scrubbed(text string) string {
	text = private.ReplaceAllString(paths.ReplaceAllString(text, "…"), "…")
	return domains.ReplaceAllString(asked.ReplaceAllString(text, "${1}…"), "…")
}
