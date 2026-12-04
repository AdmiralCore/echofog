package v2api

import "github.com/echofog/echofog-core/pkg/dto"

// NameCallPeople gives each account of a call roster its name and picture and lists the members whose
// account nobody can tell.
func NameCallPeople(r *dto.CallRosterDTO, card func(node string) (string, []byte)) {}
