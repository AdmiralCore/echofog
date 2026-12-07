package identity_test

import (
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The largest list an account can come to is signed and fits where it is carried: 16 devices with labels, 64 removals
// and a full chain.
func TestTheLargestDeviceListFits(t *testing.T) {
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	var devices []*identity.Device
	for len(devices) < identity.MaxDevices+64 {
		d, err := identity.NewDevice()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Destroy)
		devices = append(devices, d)
	}
	var gone [][]byte
	for _, d := range devices[identity.MaxDevices:] {
		gone = append(gone, d.Public())
	}
	now := time.Now()
	var known *objects.DeviceList
	seq := uint64(now.Unix())
	for i := range objects.MaxChain + 8 {
		primary := devices[i%2]
		var entries []identity.DeviceEntry
		for j, d := range devices[:identity.MaxDevices] {
			entries = append(entries, identity.DeviceEntry{Key: d.Public(), Added: now, Primary: d == primary, Label: strings.Repeat("n", 32), Lane: uint32(48 + j)})
		}
		draft, err := tw.Account.SealDeviceListWith(seq+uint64(i), uint64(now.Add(identity.DeviceListLifetime).Unix()), entries, gone, 0)
		if err != nil {
			t.Fatal(err)
		}
		signer := primary
		if i > 0 {
			signer = devices[(i-1)%2] // the primary device hands the role over
		}
		raw, err := tw.Account.SignDeviceList(draft, known, signer)
		if err != nil {
			t.Fatalf("list %d: %v", i, err)
		}
		next, err := objects.VerifyDeviceList(raw, now)
		if err != nil {
			t.Fatalf("list %d: %v", i, err)
		}
		if err := next.Follows(known, nil); err != nil {
			t.Fatalf("list %d: %v", i, err)
		}
		known = next
	}
	if n := len(known.Body.GetChain()); n != objects.MaxChain {
		t.Fatalf("%d chain entries", n)
	}
	if n := len(known.Env.Raw); n > 9216 {
		t.Fatalf("the largest list has %d bytes", n)
	}
}
