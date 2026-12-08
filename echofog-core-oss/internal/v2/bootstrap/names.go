package bootstrap

import (
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/names"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// NameServers are the name servers the signed list in force names by its #names lines. The list
// carries no card of them: a card lives days, and one that ran out would spoil the whole list.
func (m *Manager) NameServers() []names.ServerLine {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.effective()
	if l == nil {
		return nil
	}
	_, text, err := verifySigned(listMagic, l.Raw, []keys.AKey{l.Signer})
	if err != nil {
		return nil
	}
	return names.ParseList(text)
}

// RelayCard is the card the signed list in force gives for the relay of that node ID, or nil. The
// user's own entries and those of links are not asked.
func (m *Manager) RelayCard(node [32]byte) *objects.Card {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.effective()
	if l == nil {
		return nil
	}
	for _, e := range l.Entries {
		if e.Kind == KindCard && e.Card != nil && e.Card.NodeID == node && e.Card.Body.GetFlags()&objects.FlagRelay != 0 {
			return e.Card
		}
	}
	return nil
}
