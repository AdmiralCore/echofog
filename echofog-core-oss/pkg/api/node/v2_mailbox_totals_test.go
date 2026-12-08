package node

import (
	"testing"

	"github.com/stretchr/testify/require"

	v2node "github.com/echofog/echofog-core/internal/v2/node"
)

// node.json "mailbox": what a server that holds mail takes in all reaches the runtime.
func TestV2MailboxTotalsComeFromNodeJSON(t *testing.T) {
	p := newV2Peer(t, "mailtotals")
	writeV2NodeJSON(t, p.api, `{"mailbox":{"total_items":150000,"total_bytes":3221225472,"quota_items_per_day":70000,"quota_bytes_per_day":314572800},"relay":{"per_session":300,"total":4000}}`)
	var got v2node.Config
	p.api.v2h.OnConfig = func(c *v2node.Config) { got = *c }
	p.start()

	require.Equal(t, 150000, got.MailboxTotalItems)
	require.Equal(t, int64(3221225472), got.MailboxTotalBytes)
	require.Equal(t, 70000, got.MailboxQuotaItemsPerDay)
	require.Equal(t, int64(314572800), got.MailboxQuotaBytesPerDay)
	require.Equal(t, 300, got.RelayPerSession)
	require.Equal(t, 4000, got.RelayTotal)
}
