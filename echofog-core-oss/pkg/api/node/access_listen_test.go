package node

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A node with no address to answer invitations on refuses the hidden mode with an error a screen can
// tell from the others without reading its words.
func TestHiddenWithoutAListenAddressIsRefusedByItsOwnError(t *testing.T) {
	p := newV2Peer(t, "noaddr")
	p.start()
	p.api.v2h.Listen = nil // the running node keeps its listeners; the check reads the settings, which name none
	err := p.api.SetAccessMode("hidden")
	require.ErrorIs(t, err, ErrAccessNoListen)
	assert.Equal(t, "access-no-listen", AccessNoListenCode)
	st, err := p.api.GetAccessStatus()
	require.NoError(t, err)
	assert.NotEqual(t, "hidden", st.NextMode, "a refused mode is not saved")
}
