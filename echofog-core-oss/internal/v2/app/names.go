package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/names"
)

// NameFinder is the part of *names.Client that adding a contact by name needs.
type NameFinder interface {
	Lookup(ctx context.Context, name string) (names.Person, error)
	PinnedAs(name string) ([32]byte, names.Mark, bool)
	Pin(node [32]byte, p names.Person) error
}

// NameAdded is how adding by name went: "ok", "key-changed", "entry-needs-consent" or a status of
// names.StatusOf. Node is set with "ok" only: with any other status nothing was added.
type NameAdded struct {
	Status string
	Node   string
	// MovedVerified: with "key-changed", the safety code of the pinned contact had been compared.
	MovedVerified bool
}

// AddByName adds the contact an exact name leads to (names.md §4). newKey is the user's yes to a
// name that now leads to another key than the pinned one. allow records the user's consent to dial
// the entry node the link names; nil when it was not given.
func (a *App) AddByName(ctx context.Context, finder NameFinder, name string, newKey bool, allow func(link string) error) (NameAdded, error) {
	p, err := finder.Lookup(ctx, name)
	if err != nil {
		if s := names.StatusOf(err); s != "" {
			return NameAdded{Status: s}, nil
		}
		return NameAdded{}, err
	}
	if p.Reach == "" {
		return NameAdded{Status: "not-found"}, nil
	}
	if node, m, ok := finder.PinnedAs(p.Name); ok && !m.Account.Equal(p.Account) && !newKey {
		return NameAdded{Status: "key-changed", MovedVerified: a.verified(hex.EncodeToString(node[:]))}, nil
	}
	c, err := a.AddByLink(ctx, p.Reach)
	if errors.Is(err, links.ErrEntryNeedsConsent) && allow != nil {
		if err = allow(p.Reach); err == nil {
			c, err = a.AddByLink(ctx, p.Reach)
		}
	}
	switch {
	case errors.Is(err, links.ErrEntryNeedsConsent):
		return NameAdded{Status: "entry-needs-consent"}, nil
	case err != nil:
		return NameAdded{}, err
	}
	var node [32]byte
	if _, err := hex.Decode(node[:], []byte(c.Node)); err != nil {
		return NameAdded{}, fmt.Errorf("app: node ID of the contact: %w", err)
	}
	if err := finder.Pin(node, p); err != nil {
		return NameAdded{}, fmt.Errorf("app: pin the name: %w", err)
	}
	return NameAdded{Status: "ok", Node: c.Node}, nil
}

func (a *App) verified(node string) bool {
	a.cmu.Lock()
	defer a.cmu.Unlock()
	rec, err := a.loadContact(node)
	return err == nil && rec.contact(node).Verified
}
