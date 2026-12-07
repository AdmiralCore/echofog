package node

import (
	"fmt"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// v2LinkRoot gives the device link the root of the account's key tree: the key and the chain code the desktop profile keeps,
// 64 bytes, as a linked profile takes them (Node.RecoverFromRoot). The app asks for it only after the person's "yes" and wipes
// it. A locked identity gives app.ErrLinkLocked.
func (n *NodeApi) v2LinkRoot() ([]byte, error) {
	key, chain, err := n.node.V2Master()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", app.ErrLinkLocked, err)
	}
	defer zero(key)
	defer zero(chain)
	return append(append(make([]byte, 0, len(key)+len(chain)), key...), chain...), nil
}

// v2LinkAuth checks the app password again before the root leaves: an unlocked window is not enough.
func (n *NodeApi) v2LinkAuth(password string) error {
	if password == "" || n.node.VerifyPassword([]byte(password)) != nil {
		return app.ErrLinkPassword
	}
	return nil
}
