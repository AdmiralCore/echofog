package names

import "errors"

// StatusOf is the word the app shows for an error of a lookup or a search; "" for an error that
// says nothing about the name or the way to the server.
func StatusOf(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return "not-found"
	case errors.Is(err, ErrNoRelay):
		return "no-relay"
	case errors.Is(err, ErrTooHard):
		return "too-hard"
	case errors.Is(err, ErrNoNames), errors.Is(err, ErrUnavailable), errors.Is(err, ErrServerUnknown):
		return "unavailable"
	}
	return ""
}
