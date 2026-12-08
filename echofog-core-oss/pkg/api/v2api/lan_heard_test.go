package v2api

import (
	"context"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/echofog/echofog-core/internal/v2/app"
	v2rt "github.com/echofog/echofog-core/internal/v2/node"
)

// Only the contacts that have said something to this account are looked for.
func TestNearbyLooksForMutualContactsOnly(t *testing.T) {
	spoke, silent := v2rt.NodeID{1}, v2rt.NodeID{2}
	contacts := func() ([]app.Contact, error) {
		return []app.Contact{{Node: hex.EncodeToString(spoke[:])}, {Node: hex.EncodeToString(silent[:])}}, nil
	}
	devices := func(_ context.Context, id v2rt.NodeID) []v2rt.DeviceID { return []v2rt.DeviceID{{id[0]}} }
	n := NewNearby(LANHost{Contacts: contacts, Devices: devices,
		Heard: func() map[string]bool { return map[string]bool{hex.EncodeToString(spoke[:]): true} }})
	assert.Equal(t, []v2rt.LANContact{{Device: v2rt.DeviceID{1}}}, n.Contacts())
	assert.Empty(t, NewNearby(LANHost{Contacts: contacts, Devices: devices}).Contacts(), "a host that cannot tell looks for nobody")
}
