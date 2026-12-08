package node

import (
	"encoding/hex"

	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// myNodeID is "my ID" on protocol 2: the node ID of the account, which authors, reactions, members
// and contacts carry. It follows from the identity key.
func myNodeID(pub types.PeerPublicKey) string {
	id := convsync.NodeOf(pub)
	return hex.EncodeToString(id[:])
}

// AttachV2CallNodes tells the call backend whose account a call member (a device) is. The call keeps
// naming its members by device; the roster carries the account beside each.
func (n *NodeApi) AttachV2CallNodes(node func(types.PeerID) (string, bool)) {
	if b, ok := n.backends.call.(*v2CallBackend); ok {
		b.SetMemberNodes(node)
	}
}
