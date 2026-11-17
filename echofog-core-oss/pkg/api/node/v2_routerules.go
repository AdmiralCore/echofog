package node

import (
	"crypto/ed25519"
	"errors"
)

// buildRouteRulesKey is the curator's rules key of the build. It is empty in the source tree: the
// owner's key is not created or written here (SURV-8b). An empty key means signed route rules from a
// manifest are not taken (fail closed) unless the profile names a key.
var buildRouteRulesKey ed25519.PublicKey

// routeRulesKey resolves the rules key of the profile. Not implemented yet.
func routeRulesKey(set releaseSetting, release ...[]byte) (ed25519.PublicKey, error) {
	return nil, nil
}

// NetClassStatus is the "network class" setting of protocol 2 (SURV-8b).
type NetClassStatus struct {
	Protocol int `json:"protocol"`
	// Choice is the saved setting: "" automatic, "wired" or "mobile".
	Choice string `json:"choice,omitempty"`
	// Effective and Source come from the running node: the class in force and where it comes from
	// (user, platform or none).
	Effective string `json:"effective,omitempty"`
	Source    string `json:"source,omitempty"`
}

// GetNetClass reports the network class setting. Not implemented yet.
func (n *NodeApi) GetNetClass() (NetClassStatus, error) { return NetClassStatus{}, errors.New("todo") }

// SetNetClass saves the user's network class and applies it at once. Not implemented yet.
func (n *NodeApi) SetNetClass(choice string) error { return errors.New("todo") }
