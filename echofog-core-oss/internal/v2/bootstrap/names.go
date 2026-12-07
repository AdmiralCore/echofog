package bootstrap

import (
	"github.com/echofog/echofog-core/internal/v2/names"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// NameServers are the name servers of the signed list in force.
func (m *Manager) NameServers() ([]names.ServerLine, func(device [32]byte) *objects.Card) {
	return nil, func([32]byte) *objects.Card { return nil }
}
