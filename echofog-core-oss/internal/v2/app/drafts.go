package app

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// Drafts: what is being written in a chat and not sent yet. They are kept in the app's own store, which the profile's
// storage key encrypts, never in a conversation log: nothing of them is sent or synced (E29-DRAFT-1b).

var (
	// ErrBadDraft reports a draft without a chat, or with fields beyond their bounds.
	ErrBadDraft = errors.New("app: bad draft")
	// ErrDraftsFull reports a new draft beyond the limit.
	ErrDraftsFull = errors.New("app: too many drafts")
)

const (
	// MaxDrafts bounds the drafts kept.
	MaxDrafts   = 200
	maxDraftKey = 600 // a chat and a channel or a thread root
	maxDraftRef = 256
	draftPrefix = "dr/"
)

// Draft is the unsent text of one field and the message it answers.
type Draft struct {
	// Key says which field, as the window names it: "d:<peer>" or "g:<group>", then "/<channel>" or "#<thread root>".
	Key         string `json:"k"`
	Text        string `json:"t,omitempty"`
	ReplyID     string `json:"r,omitempty"`
	ReplySender string `json:"s,omitempty"`
	ReplyMine   bool   `json:"m,omitempty"`
}

func (d *Draft) valid() bool {
	return (strings.HasPrefix(d.Key, "d:") || strings.HasPrefix(d.Key, "g:")) && okShort(d.Key, maxDraftKey) &&
		len(d.Text) <= convlog.MaxTextLen && utf8.ValidString(d.Text) && okShort(d.ReplyID, maxDraftRef) && okShort(d.ReplySender, maxDraftRef)
}

// DraftPut keeps a draft; one without text and without an answer is forgotten.
func (a *App) DraftPut(d Draft) error {
	if !d.valid() {
		return ErrBadDraft
	}
	a.drmu.Lock()
	defer a.drmu.Unlock()
	key := []byte(draftPrefix + d.Key)
	if d.Text == "" && d.ReplyID == "" {
		return a.cfg.Store.Delete(key)
	}
	have, err := a.cfg.Store.Has(key)
	if err != nil {
		return err
	}
	if !have {
		all, err := a.cfg.Store.ScanFrom([]byte(draftPrefix), nil, MaxDrafts)
		if err != nil {
			return err
		}
		if len(all) >= MaxDrafts {
			return ErrDraftsFull
		}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return a.cfg.Store.Put(key, b)
}

// Drafts lists the drafts kept.
func (a *App) Drafts() ([]Draft, error) {
	es, err := a.cfg.Store.ScanFrom([]byte(draftPrefix), nil, MaxDrafts)
	if err != nil {
		return nil, err
	}
	out := []Draft{}
	for _, e := range es {
		var d Draft
		if json.Unmarshal(e.Value, &d) == nil && d.valid() {
			out = append(out, d)
		}
	}
	return out, nil
}

// dropDrafts forgets the drafts of a chat ("d:<peer>" or "g:<group>"), of its channels and threads too: the chat was
// deleted or left. The text is not worth failing that for, so a refusal of the store is only logged.
func (a *App) dropDrafts(chat string) {
	a.drmu.Lock()
	defer a.drmu.Unlock()
	es, err := a.cfg.Store.ScanFrom([]byte(draftPrefix+chat), nil, store.MaxScanLimit)
	if err != nil {
		slog.Warn("drafts of a chat not removed", "error", err)
		return
	}
	for _, e := range es {
		// the scan gives whatever begins like the chat: another one's ID may
		rest := strings.TrimPrefix(string(e.Key), draftPrefix+chat)
		if rest != "" && rest[0] != '/' && rest[0] != '#' {
			continue
		}
		if err := a.cfg.Store.Delete(e.Key); err != nil {
			slog.Warn("a draft not removed", "error", err)
		}
	}
}
