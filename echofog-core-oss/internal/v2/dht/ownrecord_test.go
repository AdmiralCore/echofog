package dht

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
)

// A DHT node stores the record of an own device, larger than what it takes under a label it does not know.
func TestTheRecordOfAnOwnDeviceIsStored(t *testing.T) {
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	defer tw.Destroy()
	now := time.Now()
	raw, err := tw.Device.SealOwnRecord([32]byte(tw.Account.NodeID()), tw.Device.Public(), make([]byte, 4096), uint64(now.Unix()), uint64(now.Add(29*24*time.Hour).Unix()))
	if err != nil {
		t.Fatal(err)
	}
	if got := newServer(t, respondAll).StoreAt(testPeer("10.0.0.0/24"), raw, now); got.Status != StatusStored {
		t.Fatalf("not stored: %+v", got)
	}
}
