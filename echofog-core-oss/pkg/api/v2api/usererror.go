package v2api

import (
	"context"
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
	if sc, ok := app.Screen(err); ok {
		e.Screen = &sc
	}
	return e
}
