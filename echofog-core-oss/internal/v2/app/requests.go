package app

import "errors"

// A message request is a direct chat that somebody outside the contacts has written into. The chat
// itself is an ordinary conversation of the log; only the contact record is missing.

var errRequestsPending = errors.New("app: message requests are not built")

// Requests lists the direct chats of strangers that hold a message, the newest first.
func (a *App) Requests() ([]ConvEntry, error) { return nil, errRequestsPending }

// AcceptRequest makes the stranger behind a message request a contact.
func (a *App) AcceptRequest(node, alias string) error { return errRequestsPending }

// DismissRequest removes a message request without blocking anybody.
func (a *App) DismissRequest(node string) error { return errRequestsPending }
