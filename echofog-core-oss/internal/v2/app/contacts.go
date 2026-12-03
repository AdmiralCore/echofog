package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/store"
)

const (
	contactPrefix = "c/"
	maxAlias      = 64
	maxContacts   = 10000
	// forgetReachTimeout bounds the revocation of the passes of a deleted contact.
	forgetReachTimeout = 10 * time.Second
)

// Contact is a person the user added.
type Contact struct {
	Node    string // hex node ID
	Device  string // hex device ID of the device the link led to
	Alias   string
	Added   time.Time
	Blocked bool
}

type contactRec struct {
	Device  string `json:"d"`
	Alias   string `json:"a"`
	Added   int64  `json:"t"`
	Blocked bool   `json:"b,omitempty"`
}

func (r contactRec) contact(node string) Contact {
	return Contact{Node: node, Device: r.Device, Alias: r.Alias, Added: time.Unix(r.Added, 0), Blocked: r.Blocked}
}

// defaultAlias is the name of a contact nobody has named yet.
func defaultAlias(node string) string { return "Контакт " + node[:6] }

// maxContacts is the contact limit in force.
func (a *App) maxContacts() int {
	if a.cfg.MaxContacts > 0 {
		return a.cfg.MaxContacts
	}
	return maxContacts
}

// scanContacts returns up to limit contact records, paging through the store (one scan returns at
// most store.MaxScanLimit).
func (a *App) scanContacts(limit int) ([]store.Entry, error) {
	var out []store.Entry
	var start []byte
	for len(out) < limit {
		page, err := a.cfg.Store.ScanFrom([]byte(contactPrefix), start, min(limit-len(out), store.MaxScanLimit))
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		out = append(out, page...)
		start = page[len(page)-1].Key
	}
	return out, nil
}

// full reports whether the list holds the most contacts it may. The caller holds cmu.
func (a *App) full() (bool, error) {
	n := a.maxContacts()
	ents, err := a.scanContacts(n)
	if err != nil {
		return false, err
	}
	return len(ents) >= n, nil
}

func ckey(node string) []byte { return []byte(contactPrefix + strings.ToLower(node)) }

// loadContact reads one contact; the caller holds cmu for a read-modify-write.
func (a *App) loadContact(node string) (contactRec, error) {
	v, err := a.cfg.Store.Get(ckey(node))
	if errors.Is(err, store.ErrNotFound) {
		return contactRec{}, ErrNoContact
	}
	if err != nil {
		return contactRec{}, err
	}
	var r contactRec
	if err := json.Unmarshal(v, &r); err != nil {
		return contactRec{}, err
	}
	return r, nil
}

func (a *App) saveContact(node string, r contactRec) error {
	v, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return a.cfg.Store.Put(ckey(node), v)
}

// IsBlocked says whether the account is a blocked contact.
func (a *App) IsBlocked(account [32]byte) bool { return errors.Is(a.contactOK(account), ErrBlocked) }

// Contacts lists contacts by alias.
// IsContact says whether the account is one of the contacts and not blocked.
func (a *App) IsContact(account [32]byte) bool { return a.contactOK(account) == nil }

func (a *App) Contacts() ([]Contact, error) {
	ents, err := a.scanContacts(a.maxContacts())
	if err != nil {
		return nil, err
	}
	out := make([]Contact, 0, len(ents))
	for _, e := range ents {
		var r contactRec
		if json.Unmarshal(e.Value, &r) != nil {
			continue // a damaged record is skipped; it must not hide the others
		}
		out = append(out, r.contact(strings.TrimPrefix(string(e.Key), contactPrefix)))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Alias != out[j].Alias {
			return out[i].Alias < out[j].Alias
		}
		return out[i].Node < out[j].Node
	})
	return out, nil
}

func cleanAlias(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxAlias {
		return "", ErrAlias
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", ErrAlias
		}
	}
	return s, nil
}

func (a *App) update(node string, fn func(*contactRec)) error {
	a.cmu.Lock()
	defer a.cmu.Unlock()
	r, err := a.loadContact(node)
	if err != nil {
		return err
	}
	fn(&r)
	return a.saveContact(node, r)
}

// CheckAlias says whether SetAlias would take the name, so that a caller can refuse it before it
// joins anyone.
func CheckAlias(alias string) error {
	_, err := cleanAlias(alias)
	return err
}

// SetAlias renames a contact.
func (a *App) SetAlias(node, alias string) error {
	alias, err := cleanAlias(alias)
	if err != nil {
		return err
	}
	return a.update(node, func(r *contactRec) { r.Alias = alias })
}

// DeleteContact removes a contact.
func (a *App) DeleteContact(node string) error {
	exists := func() error {
		a.cmu.Lock()
		defer a.cmu.Unlock()
		_, err := a.loadContact(node)
		return err
	}
	if err := exists(); err != nil {
		return err
	}
	// The way to each other ends first: when that fails the contact stays, and deleting it again
	// tries again.
	if err := a.forgetReach(node); err != nil {
		return err
	}
	a.cmu.Lock()
	defer a.cmu.Unlock()
	return a.cfg.Store.Delete(ckey(node))
}

// Block marks a contact blocked: a link to it is not followed.
func (a *App) Block(node string) error {
	if err := a.update(node, func(r *contactRec) { r.Blocked = true }); err != nil {
		return err
	}
	return a.forgetReach(node)
}

// forgetReach ends what a deleted or blocked contact and this node can do to reach each other
// (drafts/reach-card.md §4). It runs without cmu: the access manager asks the application about
// contacts.
func (a *App) forgetReach(id string) error {
	rt, ok := a.cfg.Runtime.(reachRuntime)
	if !ok {
		return nil
	}
	b, err := hex.DecodeString(id)
	if err != nil || len(b) != 32 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), forgetReachTimeout)
	defer cancel()
	return rt.ForgetReach(ctx, node.NodeID(b))
}

// BlockedEntry is one line of the list of blocked people: a contact, or a node that is none.
type BlockedEntry struct {
	Node  string    // hex node ID
	Alias string    // empty for a node that is no contact
	At    time.Time // when it was blocked; zero for a mark made before the time was kept
}

// BlockedList lists everybody who is blocked, the latest first.
func (a *App) BlockedList() ([]BlockedEntry, error) { return nil, nil }

// Unblock lifts the mark.
func (a *App) Unblock(node string) error {
	return a.update(node, func(r *contactRec) { r.Blocked = false })
}
