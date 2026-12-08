package names

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// renameGap is how often a name may be changed (names.md §3).
const renameGap = 30 * 24 * time.Hour

// Invites makes the contact link a findable name carries (names.md §3): an invitation of its own,
// with no address, through relays of the signed list.
type Invites interface {
	// Reach is the link in force and when the earliest of its terms ends; the same one while it lasts.
	Reach(ctx context.Context) (link string, ends time.Time, err error)
	// Revoke ends every link made by Reach.
	Revoke(ctx context.Context) error
}

// KeeperConfig is what the node gives the keeper.
type KeeperConfig struct {
	Client  *Client
	Invites Invites
	// Hidden says whether the node is without a listener: only such a node can be found by name
	// (names.md §3). Nil counts as a node that listens.
	Hidden func() bool
	// Account lends the account key for one claim.
	Account func(use func(*keys.Signer) error) error
}

// Keeper holds what the user wants the name to be until the server has said its last word, and
// keeps the name held.
type Keeper struct {
	cfg KeeperConfig
	mu  sync.Mutex // one wish at a time
}

// NewKeeper returns a keeper over the client's store.
func NewKeeper(cfg KeeperConfig) *Keeper { return &Keeper{cfg: cfg} }

// NeedsHidden is the refusal to a node with a listener that asks to be found by name.
const NeedsHidden = "names-needs-hidden"

func (k *Keeper) hidden() bool { return k.cfg.Hidden != nil && k.cfg.Hidden() }

// Outcome is how a wish went: "ok", the refusal of names.md §5, "unavailable", "no-relay",
// "too-hard" or NeedsHidden.
type Outcome struct {
	Status  string
	RetryAt time.Time
}

// PendingWish is a wish the server has not said its last word about.
type PendingWish struct {
	Name              string
	Findable, Release bool
	// Also is the name held while the wish is about another: it is released, or taken out of
	// search, whatever becomes of that other one.
	Also    string
	Status  string
	RetryAt time.Time
}

// State is what the settings screen shows.
type State struct {
	Name                string
	Findable            bool
	Renewed, RenameFrom time.Time
	Pending             *PendingWish
	// Queued is the claim the server keeps waiting, whatever is wished now.
	Queued *Queued
}

type kept struct {
	Name                        string
	Findable                    bool
	Renewed, Renamed, ReachEnds time.Time
	Pending                     *PendingWish
	Queued                      *Queued
}

var keptKey = []byte("kept")

func (k *Keeper) load() (kept, error) {
	var s kept
	b, err := k.cfg.Client.cfg.KV.Get(keptKey)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return s, nil
	case err != nil:
		return s, fmt.Errorf("names: read the name kept: %w", err)
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return kept{}, fmt.Errorf("names: read the name kept: %w", err)
	}
	return s, nil
}

func (k *Keeper) save(s kept) error {
	b, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("names: keep the name: %w", err)
	}
	if err := k.cfg.Client.cfg.KV.Put(keptKey, b); err != nil {
		return fmt.Errorf("names: keep the name: %w", err)
	}
	return nil
}

// State is the name as the server last accepted it and the wish that waits. It takes no lock: the
// window must not wait for a request on its way, and what is kept is written in one piece.
func (k *Keeper) State() State {
	s, err := k.load()
	if err != nil {
		return State{}
	}
	st := State{Name: s.Name, Findable: s.Findable, Renewed: s.Renewed, Pending: s.Pending, Queued: s.Queued}
	if !s.Renamed.IsZero() {
		st.RenameFrom = s.Renamed.Add(renameGap)
	}
	return st
}

// Claim takes the name, or changes to it.
func (k *Keeper) Claim(ctx context.Context, name string, findable bool) (Outcome, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	name = strings.ToLower(name)
	// a name the rules do not allow is never kept: offline it would stand in for the one held,
	// and no later release could name that
	if !Valid(name) {
		return Outcome{Status: statusName(StatusBadName)}, nil
	}
	if findable && !k.hidden() {
		return Outcome{Status: NeedsHidden}, nil
	}
	return k.apply(ctx, PendingWish{Name: name, Findable: findable})
}

// SetFindable turns «Меня можно найти по имени» on or off for the name held or waited for.
func (k *Keeper) SetFindable(ctx context.Context, on bool) (Outcome, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if on && !k.hidden() {
		return Outcome{Status: NeedsHidden}, nil
	}
	s, err := k.load()
	if err != nil {
		return Outcome{}, err
	}
	w := PendingWish{Name: s.Name, Findable: on}
	if s.Pending != nil && !s.Pending.Release {
		w.Name = s.Pending.Name
	}
	if w.Name == "" {
		return Outcome{}, ErrNotFound
	}
	return k.apply(ctx, w)
}

// Release gives the name up.
func (k *Keeper) Release(ctx context.Context) (Outcome, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	s, err := k.load()
	if err != nil {
		return Outcome{}, err
	}
	// a claim that waits, or whose answer was lost, is withdrawn as much as the name held
	name := s.Name
	if s.Queued != nil {
		name = s.Queued.Name
	}
	if s.Pending != nil {
		name = s.Pending.Name
	}
	if name == "" {
		if err := k.cfg.Invites.Revoke(ctx); err != nil {
			return Outcome{}, fmt.Errorf("names: revoke the link: %w", err)
		}
		return Outcome{Status: statusName(StatusOK)}, k.save(s)
	}
	return k.apply(ctx, PendingWish{Name: name, Release: true})
}

// Tick sends the wish that waits once its time has come, and renews the name held when that is due
// (names.md §3). The node calls it at start and from time to time.
func (k *Keeper) Tick(ctx context.Context) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	s, err := k.load()
	if err != nil {
		return err
	}
	now := k.cfg.Client.cfg.Now()
	listens := !k.hidden()
	switch {
	// the node got a listener since it asked to be found: that stops now, whatever is due
	case listens && s.Pending != nil && s.Pending.Findable:
		_, err = k.apply(ctx, PendingWish{Name: s.Pending.Name})
	case listens && s.Pending == nil && s.Findable:
		_, err = k.apply(ctx, PendingWish{Name: s.Name})
	case s.Pending != nil:
		if now.Before(s.Pending.RetryAt) {
			return nil
		}
		_, err = k.apply(ctx, *s.Pending)
	case s.Name != "" && RenewalDue(s.Renewed, s.ReachEnds, now):
		_, err = k.apply(ctx, PendingWish{Name: s.Name, Findable: s.Findable})
	}
	return err
}

// apply keeps the wish, then sends it. The caller holds mu.
func (k *Keeper) apply(ctx context.Context, w PendingWish) (Outcome, error) {
	s, err := k.load()
	if err != nil {
		return Outcome{}, err
	}
	// the link of a name that is not to be found stops at once, whatever the server hears of it
	if !w.Findable && (s.Findable || s.Pending != nil && s.Pending.Findable) {
		if err := k.cfg.Invites.Revoke(ctx); err != nil {
			return Outcome{}, fmt.Errorf("names: revoke the link: %w", err)
		}
		s.ReachEnds = time.Time{}
	}
	// whatever wish for another name turns search off, the name held leaves it at once, not when
	// the other one is given; a later wish does not drop what has not been done yet
	if !w.Findable && !w.Release && s.Findable && s.Name != w.Name {
		w.Also = s.Name
	}
	w.Status, w.RetryAt = "unavailable", time.Time{}
	// should the one in the queue be asked for again, it is not to be found either
	if !w.Findable && !w.Release && s.Queued != nil {
		s.Queued.Findable = false
	}
	s.Pending = &w
	if err := k.save(s); err != nil {
		return Outcome{}, err
	}

	if w.Release {
		return k.withdraw(ctx, s)
	}
	if w.Also != "" {
		out, err := k.send(ctx, Wish{Name: w.Also})
		if err != nil {
			return Outcome{}, err
		}
		s.Queued = s.Queued.heard(w.Also, false, out.Status)
		switch {
		case out.Status == statusName(StatusOK):
			s.Findable, s.Renewed, s.ReachEnds = false, k.cfg.Client.cfg.Now(), time.Time{}
		case waits(out.Status):
			return k.wait(s, out)
		}
		s.Pending.Also = ""
		if err := k.save(s); err != nil {
			return Outcome{}, err
		}
	}

	wish := Wish{Name: w.Name, Findable: w.Findable}
	var ends time.Time
	if w.Findable {
		if wish.Reach, ends, err = k.cfg.Invites.Reach(ctx); err != nil {
			// the link needs an entry node that holds it: there is none yet
			return k.wait(s, Outcome{Status: "no-relay"})
		}
	}
	out, err := k.send(ctx, wish)
	if err != nil {
		return Outcome{}, err
	}
	s.Queued = s.Queued.heard(w.Name, w.Findable, out.Status)
	switch {
	case waits(out.Status):
		return k.wait(s, out)
	case out.Status == statusName(StatusOK):
		now := k.cfg.Client.cfg.Now()
		if s.Name != w.Name {
			s.Name, s.Renamed = w.Name, now
		}
		s.Findable, s.Renewed, s.ReachEnds = w.Findable, now, ends
	}
	s.Pending = nil
	// refused: the claim in the queue stays the server's, so it is followed up again
	if s.Queued != nil && s.Queued.Name != w.Name {
		s.Pending = &PendingWish{Name: s.Queued.Name, Findable: s.Queued.Findable, Status: "queued"}
	}
	return out, k.save(s)
}

// withdraw releases whatever the server holds or keeps waiting for the account.
func (k *Keeper) withdraw(ctx context.Context, s kept) (Outcome, error) {
	out, err := k.send(ctx, Wish{Name: s.Pending.Name, Release: true})
	switch {
	case err != nil:
		return Outcome{}, err
	case waits(out.Status):
		return k.wait(s, out)
	case out.Status == statusName(StatusOK):
		return out, k.save(kept{Renamed: s.Renamed})
	}
	s.Pending = nil
	return out, k.save(s)
}

// send gives one claim to the server. An error is not an answer about the wish.
func (k *Keeper) send(ctx context.Context, wish Wish) (Outcome, error) {
	var answer Answer
	err := k.cfg.Account(func(account *keys.Signer) (err error) {
		answer, err = k.cfg.Client.Send(ctx, account, wish)
		return err
	})
	switch {
	case errors.Is(err, ErrNoRelay):
		return Outcome{Status: "no-relay"}, nil
	case errors.Is(err, ErrTooHard):
		return Outcome{Status: "too-hard"}, nil
	case errors.Is(err, ErrUnavailable):
		return Outcome{Status: "unavailable"}, nil
	case err != nil:
		return Outcome{}, err
	}
	out := Outcome{Status: statusName(answer.Status)}
	if answer.RetryAt != 0 {
		out.RetryAt = time.Unix(int64(answer.RetryAt), 0)
	}
	return out, nil
}

// waits says whether the server has not said its last word.
func waits(status string) bool {
	switch status {
	case "queued", "rate", "puzzle", "stale", "unavailable", "no-relay", "too-hard":
		return true
	}
	return false
}

// wait keeps the wish with the reason it waits for.
func (k *Keeper) wait(s kept, out Outcome) (Outcome, error) {
	s.Pending.Status, s.Pending.RetryAt = out.Status, out.RetryAt
	return out, k.save(s)
}

// statusName is the word of names.md §5 for a status.
func statusName(s uint32) string {
	names := [...]string{StatusOK: "ok", StatusTaken: "taken", StatusReserved: "reserved", StatusBadName: "bad-name",
		StatusTooSoon: "too-soon", StatusPuzzle: "puzzle", StatusRate: "rate", StatusStale: "stale",
		StatusInvalid: "invalid", StatusQueued: "queued"}
	if int(s) < len(names) {
		return names[s]
	}
	return "unavailable"
}
