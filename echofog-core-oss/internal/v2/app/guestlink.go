package app

import (
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// The new device before it has an account (MULTIDEVICE-2B-4). The host starts a guest node, a throwaway account kept for a few
// minutes, and this part of its app makes the invitation, takes the letters of the main device in and hands the package out.
// The guest node is not an account anyone writes to: its letters are service letters, never journaled, never shown.

var (
	// ErrNoGuest reports a guest call on a node that cannot be a guest (no link for letters) or that has no invitation yet.
	ErrNoGuest = errors.New("app: this node is not waiting for a link")
	// ErrGuestNotReady reports that the guest node has no queue at a server yet: the invitation comes a little later, ask again.
	ErrGuestNotReady = errors.New("app: the guest node is not ready yet")
)

// guestIntroRuntime is what of the runtime a guest node needs: a link of its own, to put into the invitation.
type guestIntroRuntime interface {
	LinkIntro(name string, until time.Time, public bool) ([]byte, error)
}

type guestState struct {
	mu     sync.Mutex
	pend   *devlink.Pending
	dev    *identity.Device
	inbox  devlink.Inbox
	until  time.Time
	intro  func(until time.Time) ([]byte, error) // tests: a link without a server
	from   [32]byte                              // the sender of the letters, pinned by the first one
	pinned bool
}

// SetGuestIntroForTest replaces the link the guest puts into its invitation (a test has no server to hold its queue).
func (a *App) SetGuestIntroForTest(f func(until time.Time) ([]byte, error)) {
	a.gu.mu.Lock()
	defer a.gu.mu.Unlock()
	a.gu.intro = f
}

// LinkPackage is what the new device got from the main one. Every slice is the caller's to wipe.
type LinkPackage struct {
	Root   []byte // the root of the key tree (64 bytes)
	Copy   []byte // the copy of the account (nil when it did not fit)
	List   []byte // the signed device list that names this device
	Card   []byte // the card of the main device (link.md, "cards"); may be empty
	Device []byte // the secrets of the device key of the invitation (96 bytes, the layout of the host's device record)
}

// TakeLinkLetter takes a service letter of a device link in. It reports whether the text was taken: only a node that waits for a
// link (a guest with an invitation) takes one, and only from one sender, the first that wrote a letter of the channel (the
// main device: the invitation names no sender in advance, so the first letter pins it). Then the letter is never an ordinary
// message. From anyone else, and anywhere else, the same text is an ordinary message of whoever wrote it.
func (a *App) TakeLinkLetter(from [32]byte, text string) bool {
	if !devlink.IsLetter(text) {
		return false
	}
	a.gu.mu.Lock()
	defer a.gu.mu.Unlock()
	if a.gu.pend == nil {
		return false
	}
	if !a.gu.pinned {
		a.gu.from, a.gu.pinned = from, true
	} else if a.gu.from != from {
		return false
	}
	a.gu.inbox.Take(text)
	return true
}

// GuestBegin makes the invitation of a new device: its key, a link of this guest node to write to, and the text to show as a QR
// or to paste. A second call replaces the first.
func (a *App) GuestBegin() (string, error) {
	now := a.cfg.Clock.Now()
	a.gu.mu.Lock()
	intro := a.gu.intro
	a.gu.mu.Unlock()
	if intro == nil {
		rt, ok := a.cfg.Runtime.(guestIntroRuntime)
		if !ok {
			return "", ErrNoGuest
		}
		intro = func(until time.Time) ([]byte, error) { return rt.LinkIntro("devlink", until, false) }
	}
	raw, err := intro(now.Add(devlink.GuestLife))
	if errors.Is(err, node.ErrNoCard) {
		return "", ErrGuestNotReady
	}
	if err != nil {
		return "", err
	}
	dev, err := identity.NewDevice()
	if err != nil {
		return "", err
	}
	pend, err := devlink.Begin(dev.Public(), now)
	if err != nil {
		dev.Destroy()
		return "", err
	}
	pend.SetGuest(a.cfg.Self[:], raw)
	a.gu.mu.Lock()
	defer a.gu.mu.Unlock()
	if a.gu.dev != nil {
		a.gu.dev.Destroy()
	}
	a.gu.pend, a.gu.dev, a.gu.inbox, a.gu.until = pend, dev, devlink.Inbox{}, now.Add(devlink.GuestLife)
	a.gu.from, a.gu.pinned = [32]byte{}, false
	return pend.Invitation().String(), nil
}

// GuestCode returns the six digits once the main device has answered ("" before that).
func (a *App) GuestCode() (string, error) {
	a.gu.mu.Lock()
	defer a.gu.mu.Unlock()
	if a.gu.pend == nil {
		return "", ErrNoGuest
	}
	return a.gu.pend.Poll(&a.gu.inbox, a.cfg.Clock.Now())
}

// GuestMatched records what the person said about the two codes. A "no" ends the linking.
func (a *App) GuestMatched(yes bool) error {
	a.gu.mu.Lock()
	defer a.gu.mu.Unlock()
	if a.gu.pend == nil {
		return ErrNoGuest
	}
	a.gu.pend.Matched(yes)
	if !yes {
		a.guestWipeLocked()
	}
	return nil
}

// GuestReceive returns the package once it has come (and the codes were confirmed); the guest is wiped then.
func (a *App) GuestReceive() (*LinkPackage, bool, error) {
	a.gu.mu.Lock()
	defer a.gu.mu.Unlock()
	if a.gu.pend == nil {
		return nil, false, ErrNoGuest
	}
	pk, ok, err := a.gu.pend.Receive(&a.gu.inbox, a.cfg.Clock.Now())
	if err != nil || !ok {
		return nil, false, err
	}
	out := &LinkPackage{Root: pk.Root, Copy: pk.Copy, List: pk.List, Card: pk.Card}
	err = a.gu.dev.WithSeed(func(b []byte) error { out.Device = append(out.Device, b...); return nil })
	if err == nil {
		err = a.gu.dev.Handshake().WithPrivate(func(b []byte) error { out.Device = append(out.Device, b...); return nil })
	}
	if err == nil {
		err = a.gu.dev.Masking().WithPrivate(func(b []byte) error { out.Device = append(out.Device, b...); return nil })
	}
	a.guestWipeLocked()
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// GuestEnd ends the guest part: the key of the invitation is wiped.
func (a *App) GuestEnd() {
	a.gu.mu.Lock()
	defer a.gu.mu.Unlock()
	a.guestWipeLocked()
}

func (a *App) guestWipeLocked() {
	if a.gu.dev != nil {
		a.gu.dev.Destroy()
	}
	a.gu.pend, a.gu.dev, a.gu.inbox = nil, nil, devlink.Inbox{}
	a.gu.from, a.gu.pinned = [32]byte{}, false
}

// EarlyProfileForTest says whether the profile of a stranger, who is no contact, was taken and held: a message of his
// reached TakeIncoming (a test of what is not swallowed on the way).
func (a *App) EarlyProfileForTest(from [32]byte) bool {
	a.chats.prof.mu.Lock()
	defer a.chats.prof.mu.Unlock()
	_, ok := a.chats.prof.early[hex.EncodeToString(from[:])]
	return ok
}
