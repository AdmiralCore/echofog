package app

import "errors"

// Drafts: what is being written in a chat and not sent yet.

var (
	// ErrBadDraft reports a draft without a chat, or with fields beyond their bounds.
	ErrBadDraft = errors.New("app: bad draft")
	// ErrDraftsFull reports a new draft beyond the limit.
	ErrDraftsFull = errors.New("app: too many drafts")
)

// MaxDrafts bounds the drafts kept.
const MaxDrafts = 200

// Draft is the unsent text of one field and the message it answers.
type Draft struct {
	// Key says which field, as the window names it: "d:<peer>" or "g:<group>", then "/<channel>" or "#<thread root>".
	Key                  string
	Text                 string
	ReplyID, ReplySender string
	ReplyMine            bool
}

// DraftPut keeps a draft; one without text and without an answer is forgotten.
func (a *App) DraftPut(d Draft) error { return nil }

// Drafts lists the drafts kept.
func (a *App) Drafts() ([]Draft, error) { return nil, nil }
