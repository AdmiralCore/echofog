package node_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// An anchor carries 2048 circuits in all, so that one node reached by many takes at most an eighth of
// it; any other node that relays keeps the 200 of services.md §6.5.
func TestAnAnchorCarriesTwoThousandCircuitsInAll(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		platform node.Platform
		want     int
	}{
		{"an ordinary node", node.PlatformDesktop, 200},
		{"an anchor", node.PlatformServer, 2048},
	} {
		n := newTestNodeFull(t, cards.Visible, false, nil, nil, nil, func(cfg *node.Config) {
			cfg.Profile = node.Profile{Platform: c.platform, Roles: []node.Role{node.RoleRelay}}
		})
		n.start(t)
		if got := node.RelayCircuitsInAll(n.rt); got != c.want {
			t.Errorf("%s: %d circuits in all, want %d", c.name, got, c.want)
		}
	}
}
