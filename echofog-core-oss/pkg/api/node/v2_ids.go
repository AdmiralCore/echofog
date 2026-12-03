package node

import (
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/dto"
)

// callPeople lists whose account each of the call members is.
func callPeople(members []types.PeerID, node func(types.PeerID) (string, bool)) []dto.CallMemberDTO {
	return nil
}
