package node

import "errors"

// The public link and the setting "do not show my presence"; only protocol 2 has them.

var errNeedsV2 = errors.New("this needs protocol 2")

// RevokePublicLink revokes the public link: the next contact link is a new one.
func (n *NodeApi) RevokePublicLink() error {
	if b, ok := n.backends.net.(interface{ RevokePublicLink() error }); ok {
		return b.RevokePublicLink()
	}
	return errNeedsV2
}

// HidePresence reports the setting "do not show my presence".
func (n *NodeApi) HidePresence() (bool, error) {
	if b, ok := n.backends.contact.(interface{ GetHidePresence() (bool, error) }); ok {
		return b.GetHidePresence()
	}
	return false, errNeedsV2
}

// SetHidePresence sets it.
func (n *NodeApi) SetHidePresence(on bool) error {
	if b, ok := n.backends.contact.(interface{ SetHidePresence(bool) error }); ok {
		return b.SetHidePresence(on)
	}
	return errNeedsV2
}
