package v2api

import (
	"context"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/echofog/echofog-core/internal/v2/app"
	v2rt "github.com/echofog/echofog-core/internal/v2/node"
)

// "Connected over the local network" is of the path in use, not of a contact that is only seen.
func TestLANSessionDevicesAreThoseOfALANPath(t *testing.T) {
	a, b, c := v2rt.DeviceID{1}, v2rt.DeviceID{2}, v2rt.DeviceID{3}
	got := lanSessionDevices([]v2rt.SessionStatus{{Device: a, Via: v2rt.ViaLAN}, {Device: b, Via: v2rt.ViaDirect}, {Device: c, Via: v2rt.ViaRelay}})
	assert.Equal(t, map[string]bool{hex.EncodeToString(a[:]): true}, got)
}

func TestTheStatusNamesTheContactsOverTheLocalNetwork(t *testing.T) {
	near, far := v2rt.NodeID{1}, v2rt.NodeID{2}
	strict := false
	n := NewNearby(LANHost{
		State:  func() (string, bool) { return "on", true },
		Strict: func() bool { return strict },
		Contacts: func() ([]app.Contact, error) {
			return []app.Contact{{Node: hex.EncodeToString(near[:])}, {Node: hex.EncodeToString(far[:])}}, nil
		},
		Devices: func(_ context.Context, id v2rt.NodeID) []v2rt.DeviceID { return []v2rt.DeviceID{{id[0]}} },
		Sessions: func() []v2rt.SessionStatus {
			return []v2rt.SessionStatus{{Device: v2rt.DeviceID{1}, Via: v2rt.ViaLAN}, {Device: v2rt.DeviceID{2}, Via: v2rt.ViaDirect}}
		},
	})
	assert.Equal(t, []string{hex.EncodeToString(near[:])}, n.Status().OverLAN)
	strict = true
	assert.Equal(t, []string{}, n.Status().OverLAN, "a locked switch names nobody")
}
