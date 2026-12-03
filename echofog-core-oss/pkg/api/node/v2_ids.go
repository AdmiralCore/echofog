package node

import (
	"encoding/hex"

	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/dto"
)

// myNodeID is "my ID" on protocol 2: the node ID of the account, which authors, reactions, members
// and contacts carry. It follows from the identity key, so it is known before the node starts.
func myNodeID(pub types.PeerPublicKey) string {
	id := convsync.NodeOf(pub)
	return hex.EncodeToString(id[:])
}

// AttachV2CallNodes tells the call backend whose account a call member (a device) is. The call keeps
// naming its members by device; the roster carries the account beside each.
func (n *NodeApi) AttachV2CallNodes(node func(types.PeerID) (string, bool)) {
	if b, ok := n.backends.call.(*v2CallBackend); ok {
		b.mu.Lock()
		b.node = node
		b.mu.Unlock()
	}
}

// callPeople lists whose account each of the call members is: every member ID once, those nobody
// can name left out.
func callPeople(members []types.PeerID, node func(types.PeerID) (string, bool)) []dto.CallMemberDTO {
	if node == nil {
		return nil
	}
	var out []dto.CallMemberDTO
	seen := make(map[types.PeerID]bool, len(members))
	for _, m := range members {
		if seen[m] {
			continue
		}
		seen[m] = true
		if account, ok := node(m); ok {
			out = append(out, dto.CallMemberDTO{Peer: m.String(), Node: account})
		}
	}
	return out
}
