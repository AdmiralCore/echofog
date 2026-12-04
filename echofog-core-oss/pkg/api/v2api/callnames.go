package v2api

import (
	"slices"

	"github.com/echofog/echofog-core/pkg/dto"
)

// NameCallPeople gives each account of a call roster its name and picture, as card knows them, and
// lists the members whose account nobody can tell. Only the account is looked up: nothing a call says
// about its members names them.
func NameCallPeople(r *dto.CallRosterDTO, card func(node string) (string, []byte)) {
	if card == nil {
		return
	}
	known := make(map[string]bool, len(r.People))
	for i := range r.People {
		p := &r.People[i]
		known[p.Peer] = true
		name, avatar := card(p.Node)
		p.Name = name
		if len(avatar) > 0 {
			p.Avatar = pictureDataURL(avatar)
		}
	}
	for _, m := range append(slices.Clone(r.Members), r.Coordinator) {
		if m != "" && m != r.Self && !known[m] {
			known[m] = true
			r.Unknown = append(r.Unknown, m)
		}
	}
}
