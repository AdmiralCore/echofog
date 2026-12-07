package app

import (
	"crypto/sha512"
	"fmt"
	"strings"
)

// The safety code of two accounts is what their owners compare, each on their own screen, to know that no other
// account was slipped in between. A node ID is the hash of the account key, so the code is one of the two account
// keys: devices come and go without changing it, and a contact cannot change the account behind its node ID.
const (
	safetyLabel  = "echofog-safety-code-v1"
	safetyGroups = 12 // of five digits each
)

// SafetyCode is the safety code of two accounts, by their node IDs; the order does not matter. It is 12 groups of
// five digits: each group is five bytes of SHA-512(safetyLabel ‖ lower ID ‖ higher ID), big-endian, mod 100000.
func SafetyCode(a, b [32]byte) string {
	if string(a[:]) > string(b[:]) {
		a, b = b, a
	}
	h := sha512.Sum512(append(append([]byte(safetyLabel), a[:]...), b[:]...))
	groups := make([]string, safetyGroups)
	for i := range groups {
		var n uint64
		for _, c := range h[i*5 : i*5+5] {
			n = n<<8 | uint64(c)
		}
		groups[i] = fmt.Sprintf("%05d", n%100000)
	}
	return strings.Join(groups, " ")
}

// Safety is the safety code of me and the contact, and whether the user marked it as compared.
func (a *App) Safety(node string) (code string, verified bool, err error) {
	id, ok := nodeOfHex(node)
	if !ok {
		return "", false, ErrNoContact
	}
	a.cmu.Lock()
	r, err := a.loadContact(node)
	a.cmu.Unlock()
	if err != nil {
		return "", false, err
	}
	return SafetyCode(a.cfg.Self, id), r.Verified, nil
}

// SetVerified keeps or takes away the user's mark that the safety code of the contact was compared. The mark is
// this device's own.
func (a *App) SetVerified(node string, on bool) error {
	marked := false
	err := a.update(node, func(r *contactRec) {
		marked = on && !r.Verified
		r.Verified = on
	})
	if err != nil || !marked {
		return err
	}
	return a.AddLocalNotice(node, LocalCodeVerified)
}
