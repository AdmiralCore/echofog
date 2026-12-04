package app

import (
	"errors"
	"strings"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// A message request is a direct chat that somebody outside the contacts has written into and has got
// nothing back from. The chat itself is an ordinary conversation of the log; only the contact record
// is missing, so nothing about requests is stored apart.

// asks reports whether the other side of a direct chat has written and no event of this account is in
// it. A chat that holds own events (a former contact's, as a rule) is never a request: removing it
// would also forget how far the own numbering went, and the next messages would repeat it. The caller
// has found no contact record.
func asks(l *convlog.Log, c convlog.Conv) bool {
	return l.AuthorSeq(c, c.Peer) > 0 && l.AuthorSeq(c, l.Self()) == 0
}

// Requests lists the chats where a message request waits, the newest first.
func (a *App) Requests() ([]ConvEntry, error) {
	all, err := a.Conversations()
	if err != nil {
		return nil, err
	}
	var out []ConvEntry
	for _, e := range all {
		if e.Asks {
			out = append(out, e)
		}
	}
	return out, nil
}

// request finds the message request of node: ErrNoContact when there is none, so that neither call
// below works on a contact, a node that has not written or a chat that was answered.
func (a *App) request(node string) (ConvEntry, error) {
	reqs, err := a.Requests()
	if err != nil {
		return ConvEntry{}, err
	}
	for _, e := range reqs {
		if e.Ref.ID == node {
			return e, nil
		}
	}
	return ConvEntry{}, ErrNoContact
}

// AcceptRequest makes the stranger behind a message request a contact; an empty alias takes the
// default name. The record has no device: only a link names one.
func (a *App) AcceptRequest(node, alias string) error {
	if _, err := a.request(node); err != nil {
		return err
	}
	if strings.TrimSpace(alias) == "" {
		alias = defaultAlias(node)
	}
	alias, err := cleanAlias(alias)
	if err != nil {
		return err
	}
	a.cmu.Lock()
	defer a.cmu.Unlock()
	if _, err := a.loadContact(node); !errors.Is(err, ErrNoContact) {
		return err // added meanwhile (nil), or the record cannot be read
	}
	if full, err := a.full(); err != nil {
		return err
	} else if full {
		return ErrTooManyContacts
	}
	if err := a.saveContact(node, contactRec{Alias: alias, Added: a.cfg.Clock.Now().Unix()}); err != nil {
		return err
	}
	return a.forgetMark(node)
}

// DismissRequest removes a message request without blocking anybody: the conversation is forgotten
// on this device and comes back when its events do.
func (a *App) DismissRequest(node string) error {
	e, err := a.request(node)
	if err != nil {
		return err
	}
	return a.dropRequest(e)
}

// dropRequest forgets the conversation of a message request on this device.
func (a *App) dropRequest(e ConvEntry) error {
	cv, err := a.convs()
	if err != nil {
		return err
	}
	metas, err := cv.Log().Conversations()
	if err != nil {
		return err
	}
	for _, m := range metas {
		if m.Conv != e.Conv {
			continue
		}
		if c, ok := convOfMeta(m); ok && c.Kind == convlog.KindDM {
			if err := cv.Log().Drop(c); err != nil {
				return err
			}
			a.dropDrafts("d:" + e.Ref.ID)
			return a.forgetMark(e.Ref.ID)
		}
	}
	return ErrNoContact
}
