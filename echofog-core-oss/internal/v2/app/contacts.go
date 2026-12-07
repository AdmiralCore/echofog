package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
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
	// blockedPrefix keeps the blocked nodes that are no contacts: such a mark is not a record of the contact
	// book, takes no place in it and goes whole when the block is lifted.
	blockedPrefix = "bs/"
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
	// Verified: the user compared the safety code with this contact.
	Verified bool
}

type contactRec struct {
	Device  string `json:"d"`
	Alias   string `json:"a"`
	Added   int64  `json:"t"`
	Blocked bool   `json:"b,omitempty"`
	// BlockedAt is when the contact was blocked; a mark made before the time was kept has none.
	BlockedAt int64 `json:"bt,omitempty"`
	Verified  bool  `json:"v,omitempty"`
}

func (r contactRec) contact(node string) Contact {
	return Contact{Node: node, Device: r.Device, Alias: r.Alias, Added: time.Unix(r.Added, 0), Blocked: r.Blocked, Verified: r.Verified}
}

// defaultAlias is the name of a contact nobody has named yet.
func defaultAlias(node string) string { return "Контакт " + node[:6] }

var unnamed = regexp.MustCompile(`^Контакт ([0-9A-Za-z]{6})$`)

// UnnamedContact is the ID inside the name of a contact nobody has named yet, "" for any other name: a screen says
// such a name in its own language.
func UnnamedContact(name string) string {
	if m := unnamed.FindStringSubmatch(name); m != nil {
		return m[1]
	}
	return ""
}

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
	return a.scanPrefix(contactPrefix, limit)
}

func (a *App) scanPrefix(prefix string, limit int) ([]store.Entry, error) {
	var out []store.Entry
	var start []byte
	for len(out) < limit {
		page, err := a.cfg.Store.ScanFrom([]byte(prefix), start, min(limit-len(out), store.MaxScanLimit))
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

func bkey(node string) []byte { return []byte(blockedPrefix + strings.ToLower(node)) }

// blockedRec is the mark of a blocked node that is no contact.
type blockedRec struct {
	At int64 `json:"t"`
}

// loadContact reads one contact; the caller holds cmu for a read-modify-write. A node that is no contact and
// is blocked answers ErrBlocked, so that nothing takes it for a node that may be added or written to.
func (a *App) loadContact(node string) (contactRec, error) {
	v, err := a.cfg.Store.Get(ckey(node))
	if errors.Is(err, store.ErrNotFound) {
		switch _, berr := a.cfg.Store.Get(bkey(node)); {
		case berr == nil:
			return contactRec{}, ErrBlocked
		case !errors.Is(berr, store.ErrNotFound):
			return contactRec{}, berr
		}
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

// DMWritable says whether the direct chat with a node takes what I write: a contact that is not blocked.
func (a *App) DMWritable(node string) bool {
	a.cmu.Lock()
	defer a.cmu.Unlock()
	r, err := a.loadContact(node)
	return err == nil && !r.Blocked
}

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
	err := a.cfg.Store.Delete(ckey(node))
	a.cmu.Unlock()
	if err == nil {
		a.dropDrafts("d:" + node)
		a.cancelOffersTo(node)
		err = a.dropLocalNotices(node)
	}
	return err
}

// Block marks a node blocked, a contact or not: a link to it is not followed and what it sends is dropped.
func (a *App) Block(node string) error {
	if err := a.markBlocked(node); err != nil {
		return err
	}
	a.cancelOffersTo(node)
	return a.forgetReach(node)
}

// markBlocked writes the mark; a block again keeps the time of the first one.
func (a *App) markBlocked(node string) error {
	a.cmu.Lock()
	defer a.cmu.Unlock()
	r, err := a.loadContact(node)
	switch {
	case errors.Is(err, ErrBlocked):
		return nil
	case errors.Is(err, ErrNoContact):
		return a.blockStranger(node)
	case err != nil:
		return err
	case r.Blocked:
		return nil
	}
	r.Blocked, r.BlockedAt = true, a.cfg.Clock.Now().Unix()
	return a.saveContact(node, r)
}

// blockStranger keeps the mark of a node that is no contact; the caller holds cmu.
func (a *App) blockStranger(node string) error {
	id, ok := nodeBytes(node)
	if !ok {
		return ErrNoContact
	}
	if id == a.cfg.Self {
		return ErrSelf
	}
	n := a.maxContacts()
	ents, err := a.scanPrefix(blockedPrefix, n)
	if err != nil {
		return err
	}
	if len(ents) >= n {
		return ErrTooManyBlocked
	}
	v, err := json.Marshal(blockedRec{At: a.cfg.Clock.Now().Unix()})
	if err != nil {
		return err
	}
	return a.cfg.Store.Put(bkey(node), v)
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
func (a *App) BlockedList() ([]BlockedEntry, error) {
	var out []BlockedEntry
	at := func(unix int64) time.Time {
		if unix == 0 {
			return time.Time{}
		}
		return time.Unix(unix, 0)
	}
	ents, err := a.scanContacts(a.maxContacts())
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		var r contactRec
		if json.Unmarshal(e.Value, &r) == nil && r.Blocked {
			out = append(out, BlockedEntry{Node: strings.TrimPrefix(string(e.Key), contactPrefix), Alias: r.Alias, At: at(r.BlockedAt)})
		}
	}
	if ents, err = a.scanPrefix(blockedPrefix, a.maxContacts()); err != nil {
		return nil, err
	}
	for _, e := range ents {
		var r blockedRec
		_ = json.Unmarshal(e.Value, &r) // a damaged mark still blocks, so it is listed, without a time
		out = append(out, BlockedEntry{Node: strings.TrimPrefix(string(e.Key), blockedPrefix), At: at(r.At)})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.After(out[j].At)
		}
		return out[i].Node < out[j].Node
	})
	return out, nil
}

// Unblock lifts the mark. The mark of a node that is no contact goes whole.
func (a *App) Unblock(node string) error {
	a.cmu.Lock()
	defer a.cmu.Unlock()
	r, err := a.loadContact(node)
	if errors.Is(err, ErrBlocked) {
		return a.cfg.Store.Delete(bkey(node))
	}
	if err != nil {
		return err
	}
	r.Blocked, r.BlockedAt = false, 0
	return a.saveContact(node, r)
}
