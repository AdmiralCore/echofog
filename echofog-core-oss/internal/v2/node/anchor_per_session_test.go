package node_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// Only an anchor (a server that relays) carries 256 circuits for one session, or the number of its
// node.json; any other node that relays keeps the 16 of services.md §6.5, whatever it is told.
func TestOnlyAnAnchorCarriesMoreCircuitsForASession(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		platform node.Platform
		set      int
		want     int
	}{
		{"an ordinary node", node.PlatformDesktop, 0, 16},
		{"an ordinary node with the setting", node.PlatformDesktop, 300, 16},
		{"an anchor", node.PlatformServer, 0, 256},
		{"an anchor with the setting", node.PlatformServer, 300, 300},
	} {
		n := newTestNodeFull(t, cards.Visible, false, nil, nil, nil, func(cfg *node.Config) {
			cfg.Profile = node.Profile{Platform: c.platform, Roles: []node.Role{node.RoleRelay}}
			cfg.RelayPerSession = c.set
		})
		n.start(t)
		if got := node.RelayCircuitsPerSession(n.rt); got != c.want {
			t.Errorf("%s: %d circuits per session, want %d", c.name, got, c.want)
		}
	}
}
