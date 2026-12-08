package node

import (
	"errors"
	"fmt"

	"github.com/awnumar/memguard"
	"github.com/echofog/echofog-core/internal/protection/core/identity"
)

// ChangePassword seals the identity root again with newPassword, after checking oldPassword. The
// root is the only thing sealed with the password (everything else derives from it), so this is
// the whole change: the identity, the recovery phrase, the wallet and the data stay as they are.
// The root gets a new salt, which the unlock remembered on this computer would no longer match:
// it is sealed again with the new password, and if that fails it is deleted, so the next start
// asks the password instead of failing.
func (n *Node) ChangePassword(oldPassword, newPassword []byte) error {
	if n.identity == nil {
		return errors.New("node is not logged in")
	}
	if len(newPassword) == 0 {
		return errors.New("the new password is empty")
	}
	done, err := n.useProfile()
	if err != nil {
		return err
	}
	defer done()
	// UnlockKey, Save and remember wipe what they are given: each gets its own copy
	key, err := n.identity.UnlockKey(append([]byte(nil), oldPassword...))
	if errors.Is(err, identity.ErrInvalidPass) {
		return ErrWrongPassword
	}
	if err != nil {
		return err
	}
	memguard.WipeBytes(key)

	// what the remembered unlock keeps, read while it still opens
	remembered, askPayments := n.RememberedUnlock()
	// protocol 2: the old database holds the old password and goes with it. Noted before the new one
	// is written, so that a stop in between leaves nothing of the old.
	retire := n.Cfg.IsV2() && n.hasDatabase() && n.rootFileSound()
	if retire {
		if err := n.markRemoval(); err != nil {
			return err
		}
	}
	if err := n.identity.Save(append([]byte(nil), newPassword...)); err != nil {
		if retire {
			err = errors.Join(err, removeIfThere(rootFilePath(n.Cfg)+removingExt))
		}
		return fmt.Errorf("could not seal the identity with the new password: %w", err)
	}
	if retire {
		if err := n.removeOldDatabase(); err != nil {
			n.Logger.Warn("The old database could not be removed yet; the next start does it", "err", err)
		}
	}
	if remembered {
		if err := n.remember(rememberProtector, append([]byte(nil), newPassword...), askPayments); err != nil {
			n.Logger.Warn("The remembered unlock could not follow the new password; it is dropped and the next start asks the password", "err", err)
			_ = ForgetUnlock(n.Cfg)
		}
	}
	n.Logger.Info("App password changed")
	return nil
}
