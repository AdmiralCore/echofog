package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"

	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// Linking a new device (LINK, MULTIDEVICE-2-LINK), the main device's side: the person pastes or scans the text the new
// device shows; the app answers on the channel and gives back six digits; the person compares them with the other screen and
// says yes or no (LinkConfirm); on yes the new device goes into the account's device list and receives the package.

var (
	// ErrLinkOff reports a node that cannot link a device: no channel, or a runtime that holds no device list.
	// ErrLinkOwner reports a "yes" of a host that has no proof of who holds it (a phone, LinkAuth wraps it).
	ErrLinkOwner = errors.New("app: the owner of the device did not confirm")
	// ErrLinkPassword reports a "yes" without the right app password (LinkAuth wraps it).
	ErrLinkPassword = errors.New("app: wrong app password")
	ErrLinkOff      = errors.New("app: linking a device is not available here")
	// ErrLinkLocked reports a host whose keys are locked: it has no root to hand over (LinkRoot wraps it).
	ErrLinkLocked = errors.New("app: the profile is locked")
	// ErrNoLinking reports a confirmation with nothing to confirm.
	ErrNoLinking = errors.New("app: no device is being linked")
)

// deviceLinkRuntime is what of the runtime linking needs: the primary device adds the device to the list and holds the account secret.
type deviceLinkRuntime interface {
	AddLinkedDevice(key []byte) ([]byte, error)
}

// ownCardRuntime gives the card of this device for the new one (link.md, "cards").
type ownCardRuntime interface {
	OwnCardFor(key []byte) ([]byte, error)
}

type linkState struct {
	mu  sync.Mutex
	reg devlink.Registry
	cur *devlink.Approval
	ch  devlink.Channel // where the package of cur goes
}

// guestRuntime is what of the runtime writing to a guest node needs: its link is taken in as the way to its queue.
type guestRuntime interface {
	OfferLink(account [32]byte, in *chatpb.LinkIntro) error
}

// LinkScan takes the text of a new device's invitation in and returns the six digits to compare. Only the primary device links.
func (a *App) LinkScan(text string) (string, error) {
	if _, ok := a.cfg.Runtime.(deviceLinkRuntime); !ok || a.cfg.LinkRoot == nil {
		return "", ErrLinkOff
	}
	if st := a.DeviceState(); st.ReadOnly || !st.Primary {
		return "", ErrNotPrimaryDevice
	}
	ch, err := a.linkChannel(text)
	if err != nil {
		return "", err
	}
	ap, err := a.lk.reg.Scan(text, ch, a.cfg.Clock.Now())
	if err != nil {
		return "", err
	}
	a.lk.mu.Lock()
	a.lk.cur, a.lk.ch = ap, ch
	a.lk.mu.Unlock()
	return ap.Code(), nil
}

// ErrLinkCode reports that the digits typed on this device are not those of the new one.
var ErrLinkCode = errors.New("app: the code does not match")

// ErrNotPrimaryDevice reports that this device only reads: the account is linked from its primary device.
var ErrNotPrimaryDevice = errors.New("app: only the primary device links another one")

// LinkConfirm is the answer of the person to "link this device?". A yes takes the six digits of the new device, typed on
// this one: whoever merely showed the invitation does not get the account by a "yes" pressed in passing (LINK-PHISH-1).
// On yes it lists the device and sends the package; on no it forgets the linking (the invitation stays used up).
func (a *App) LinkConfirm(ctx context.Context, yes bool, code, password string) error {
	a.lk.mu.Lock()
	ap, ch := a.lk.cur, a.lk.ch
	a.lk.cur, a.lk.ch = nil, nil
	a.lk.mu.Unlock()
	if ap == nil {
		return ErrNoLinking
	}
	if !yes {
		return nil
	}
	// asked again: the account may have been handed to another device since the scan
	if st := a.DeviceState(); st.ReadOnly || !st.Primary {
		return ErrNotPrimaryDevice
	}
	// a failure before the package is on the channel leaves the linking as it was, so that "yes" can be said again: the device
	// is in the list (listing it twice changes nothing), and the invitation is not used up for nothing
	retry := func(err error) error {
		if err != nil {
			a.lk.mu.Lock()
			if a.lk.cur == nil {
				a.lk.cur, a.lk.ch = ap, ch
			}
			a.lk.mu.Unlock()
		}
		return err
	}
	if strings.ReplaceAll(strings.TrimSpace(code), " ", "") != ap.Code() {
		return retry(ErrLinkCode) // before the owner is asked: a mistyped digit does not spend a proof
	}
	if a.cfg.LinkAuth != nil {
		if err := a.cfg.LinkAuth(password); err != nil {
			return retry(err) // nothing was listed or sent: the person types it again
		}
	}
	rt, ok := a.cfg.Runtime.(deviceLinkRuntime)
	if !ok {
		return ErrLinkOff
	}
	copyBytes, err := a.AccountCopyPlain(ctx)
	if err != nil {
		return retry(err)
	}
	if a.cfg.LinkRoot == nil {
		return ErrLinkOff
	}
	root, err := a.cfg.LinkRoot()
	if err != nil {
		return retry(err)
	}
	defer func() {
		for i := range root {
			root[i] = 0
		}
	}()
	list, err := rt.AddLinkedDevice(ap.Device())
	if err != nil {
		return retry(err)
	}
	pk := &devlink.Package{Root: root, Copy: copyBytes, List: list}
	if oc, ok := a.cfg.Runtime.(ownCardRuntime); ok {
		// without it the two devices could not write to each other: "yes" is said again when there is a queue. A
		// channel of the host (no guest node) may link a device on a node that keeps no mail at all.
		_, overMail := ch.(*devlink.Outbox)
		if pk.Card, err = oc.OwnCardFor(ap.Device()); err != nil && (overMail || !errors.Is(err, node.ErrNoCard)) {
			return retry(err)
		}
	}
	err = ap.Send(ch, pk, true, a.cfg.Clock.Now())
	if errors.Is(err, devlink.ErrTooLarge) {
		// a copy too big for letters is left out: the new device gets the account and the list, and its spaces come by their own sync
		pk.Copy = nil
		err = ap.Send(ch, pk, true, a.cfg.Clock.Now())
	}
	if errors.Is(err, devlink.ErrReplay) {
		return err // the package went already
	}
	return retry(err)
}

// linkChannel is where this linking talks to the new device: the channel the host gave (a direct link), or, when the
// invitation names a guest node, letters of chat/2 to that node over its link (the new device has no account yet).
func (a *App) linkChannel(text string) (devlink.Channel, error) {
	inv, err := devlink.ParseInvitation(text)
	if err != nil {
		return nil, err
	}
	if len(inv.GuestIntro) == 0 {
		if a.cfg.LinkChannel == nil {
			return nil, ErrLinkOff
		}
		return a.cfg.LinkChannel, nil
	}
	rt, ok := a.cfg.Runtime.(guestRuntime)
	if !ok || a.cfg.Chat == nil || len(inv.GuestAccount) != 32 {
		return nil, ErrLinkOff
	}
	li, err := chatpb.ParseLinkIntro(inv.GuestIntro)
	if err != nil {
		return nil, devlink.ErrInvite
	}
	var guest [32]byte
	copy(guest[:], inv.GuestAccount)
	if err := rt.OfferLink(guest, li); err != nil {
		return nil, err
	}
	return &devlink.Outbox{Send: func(t string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := a.cfg.Chat.Send(ctx, guest, &chatpb.PersonalMessageProto{Text: t})
		return err
	}}, nil
}
