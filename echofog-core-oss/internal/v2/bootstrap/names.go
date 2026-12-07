package bootstrap

import (
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/names"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// NameServers are the name servers of the signed list in force and the card of each, taken from the
// entry of the same list that names its device: nil when the list has none, and then that server is
// not dialed at all.
func (m *Manager) NameServers() ([]names.ServerLine, func(device [32]byte) *objects.Card) {
	cards := map[[32]byte]*objects.Card{}
	of := func(device [32]byte) *objects.Card { return cards[device] }
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.effective()
	if l == nil {
		return nil, of
	}
	_, text, err := verifySigned(listMagic, l.Raw, []keys.AKey{l.Signer})
	if err != nil {
		return nil, of
	}
	for _, e := range l.Entries {
		if e.Kind == KindCard && e.Card != nil {
			cards[e.Card.DeviceID] = e.Card
		}
	}
	return names.ParseList(text), of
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
