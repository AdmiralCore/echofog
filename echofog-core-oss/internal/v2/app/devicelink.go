package app

import (
	"context"
	"errors"
	"sync"

	"github.com/echofog/echofog-core/internal/v2/devlink"
)

// Linking a new device (LINK, MULTIDEVICE-2-LINK), the main device's side: the person pastes or scans the text the new
// device shows; the app answers on the channel and gives back six digits; the person compares them with the other screen and
// says yes or no (LinkConfirm); on yes the new device goes into the account's device list and receives the package.

var (
	// ErrLinkOff reports a node that cannot link a device: no channel, or a runtime that holds no device list.
	ErrLinkOff = errors.New("app: linking a device is not available here")
	// ErrNoLinking reports a confirmation with nothing to confirm.
	ErrNoLinking = errors.New("app: no device is being linked")
)

// deviceLinkRuntime is what of the runtime linking needs: the primary device adds the device to the list and holds the account secret.
type deviceLinkRuntime interface {
	AddLinkedDevice(key []byte) ([]byte, error)
}

type linkState struct {
	mu  sync.Mutex
	reg devlink.Registry
	cur *devlink.Approval
}

// LinkScan takes the text of a new device's invitation in and returns the six digits to compare. Only the primary device links.
func (a *App) LinkScan(text string) (string, error) {
	if _, ok := a.cfg.Runtime.(deviceLinkRuntime); !ok || a.cfg.LinkChannel == nil || a.cfg.LinkRoot == nil {
		return "", ErrLinkOff
	}
	if st := a.DeviceState(); st.ReadOnly || !st.Primary {
		return "", ErrNotPrimaryDevice
	}
	ap, err := a.lk.reg.Scan(text, a.cfg.LinkChannel, a.cfg.Clock.Now())
	if err != nil {
		return "", err
	}
	a.lk.mu.Lock()
	a.lk.cur = ap
	a.lk.mu.Unlock()
	return ap.Code(), nil
}

// ErrNotPrimaryDevice reports that this device only reads: the account is linked from its primary device.
var ErrNotPrimaryDevice = errors.New("app: only the primary device links another one")

// LinkConfirm is the answer of the person to "is this your device, do the codes match?". On yes it lists the device and sends the
// package; on no it forgets the linking (the invitation stays used up).
func (a *App) LinkConfirm(ctx context.Context, yes bool) error {
	a.lk.mu.Lock()
	ap := a.lk.cur
	a.lk.cur = nil
	a.lk.mu.Unlock()
	if ap == nil {
		return ErrNoLinking
	}
	if !yes {
		return nil
	}
	rt, ok := a.cfg.Runtime.(deviceLinkRuntime)
	if !ok {
		return ErrLinkOff
	}
	copyBytes, err := a.AccountCopyPlain(ctx)
	if err != nil {
		return err
	}
	if a.cfg.LinkRoot == nil {
		return ErrLinkOff
	}
	root, err := a.cfg.LinkRoot()
	if err != nil {
		return err
	}
	defer func() {
		for i := range root {
			root[i] = 0
		}
	}()
	list, err := rt.AddLinkedDevice(ap.Device())
	if err != nil {
		return err
	}
	return ap.Send(a.cfg.LinkChannel, &devlink.Package{Root: root, Copy: copyBytes, List: list}, true, a.cfg.Clock.Now())
}
