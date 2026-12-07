package node_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// The configuration of a node sets what its anchor holds in all; it changes nothing of an ordinary
// relay.
func TestTheTotalsOfAnAnchorComeFromTheConfigurationOfTheNode(t *testing.T) {
	t.Parallel()
	relayOn := func(p node.Platform) *testNode {
		n := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{newCarrierQueue()}, nil, func(c *node.Config) {
			c.Profile = node.Profile{Platform: p, Roles: []node.Role{node.RoleMailbox}}
			c.MailboxTotalItems, c.MailboxTotalBytes = 150_000, 150<<20
			c.MailboxQuotaItemsPerDay = 70_000
			c.MailboxQuotaBytesPerDay = 300 << 20
		})
		n.start(t)
		return n
	}
	want := mailbox.AnchorLimits()
	want.TotalItems, want.TotalBytes = 150_000, 150<<20
	want.QuotaItemsPerDay, want.QuotaBytesPerDay = 70_000, 300<<20
	if got := node.MailboxLimits(relayOn(node.PlatformServer).rt); got != want {
		t.Fatalf("a server: %+v", got)
	}
	if got := node.MailboxLimits(relayOn(node.PlatformDesktop).rt); got != mailbox.DefaultLimits() {
		t.Fatalf("a desktop relay: %+v", got)
	}
}
