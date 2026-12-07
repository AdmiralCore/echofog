package node

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A node on a full disk still starts and shows its chats: the window can say what is
// wrong and the user can make room from it.
func TestV2DiskFullStillStarts(t *testing.T) {
	p := newV2Peer(t, "full")
	was := v2FreeSpace
	t.Cleanup(func() { v2FreeSpace = was })
	v2FreeSpace = func(string) (uint64, error) { return 0, nil }
	require.NoError(t, p.api.StartNode())
	t.Cleanup(p.api.StopNode)
	_, err := p.api.ChatRows()
	require.NoError(t, err)
}
