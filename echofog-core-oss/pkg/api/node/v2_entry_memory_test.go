package node

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The screen makes its own entry service at every call: all of them, and the keeper's, hold one memory.
func TestTheStackHasOneEntryMemory(t *testing.T) {
	p := newV2Peer(t, "memory")
	asClient(p)
	p.start()
	s := p.api.v2s
	require.NotNil(t, s.entry().Memory())
	require.Same(t, s.entry().Memory(), p.api.entry().Memory())
	require.Same(t, s.memory(), s.entry().Memory())
}
