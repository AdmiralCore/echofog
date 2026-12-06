package identity_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The primary device numbers the devices of a list: itself 1, the others after it, never a number given out before, and
// none past MaxLane.
func TestThePrimaryNumbersTheDevices(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	acct, err := identity.FromMaster(make([]byte, 32), make([]byte, 32), identity.DefaultAccount)
	if err != nil {
		t.Fatal(err)
	}
	dev := func() *identity.Device {
		d, err := identity.NewDevice()
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	read := func(raw []byte, err error) *objects.DeviceList {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		dl, err := objects.VerifyDeviceList(raw, now)
		if err != nil {
			t.Fatal(err)
		}
		return dl
	}
	main, second, third := dev(), dev(), dev()
	one := read(acct.IssueDeviceList(nil, main, now, false))
	if got := read(acct.NumberDeviceList(one, main.Public(), 0, now)); identity.DeviceRole(got, main.Public()).Lane != 0 {
		t.Fatal("a lone device was numbered")
	}
	two := read(acct.IssueDeviceListFor(one, second.Public(), now, false))
	two = read(acct.NumberDeviceList(two, main.Public(), 0, now))
	m, s := identity.DeviceRole(two, main.Public()), identity.DeviceRole(two, second.Public())
	if m.Lane != 1 || s.Lane != 2 || m.Taken != 1<<2 || s.Taken != 1<<1 || two.Body.GetLastLane() != 2 {
		t.Fatalf("main %+v, second %+v, last %d", m, s, two.Body.GetLastLane())
	}
	// numbers survive a renewal, and one known to be given out is not given again
	renewed := read(acct.RenewDeviceList(two, now.Add(time.Hour)))
	if identity.DeviceRole(renewed, second.Public()).Lane != 2 || renewed.Body.GetLastLane() != 2 {
		t.Fatal("a renewal lost the numbers")
	}
	three := read(acct.IssueDeviceListFor(renewed, third.Public(), now, false))
	three = read(acct.NumberDeviceList(three, main.Public(), 9, now))
	if got := identity.DeviceRole(three, third.Public()).Lane; got != 10 {
		t.Fatalf("the third device has lane %d", got)
	}
	full := read(acct.IssueDeviceListFor(two, third.Public(), now, false))
	full = read(acct.NumberDeviceList(full, main.Public(), identity.MaxLane, now))
	if got := identity.DeviceRole(full, third.Public()).Lane; got != 0 {
		t.Fatalf("a number past the limit: %d", got)
	}
}
