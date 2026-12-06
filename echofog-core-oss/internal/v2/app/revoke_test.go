package app

import (
	"bytes"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/identity"
)

type revokeRuntime struct {
	gone, copied bool
	removed      []byte
}

func (r *revokeRuntime) DeviceRole() identity.Role   { return identity.Role{Devices: 1} }
func (r *revokeRuntime) MakeDevicePrimary() error    { return nil }
func (r *revokeRuntime) RevokeDevice(k []byte) error { r.removed = k; return nil }
func (r *revokeRuntime) Revoked() bool               { return r.gone }
func (r *revokeRuntime) RevokedCopy() bool           { return r.gone && r.copied }

func TestARemovedDeviceSaysSo(t *testing.T) {
	rt := &revokeRuntime{copied: true}
	var dr deviceRevoker = rt
	st := deviceStateOf(rt)
	if st.Revoked || st.Erase {
		t.Fatalf("before: %+v", st)
	}
	rt.gone = true
	st = deviceStateOf(rt)
	if !st.Revoked || !st.Erase || !st.ReadOnly || st.Banner != RevokedDeviceText {
		t.Fatalf("after: %+v", st)
	}
	if err := revokeByID(dr, "ed01"); err != nil || !bytes.Equal(rt.removed, []byte{0xed, 0x01}) {
		t.Fatalf("by id: %v %x", err, rt.removed)
	}
	if err := revokeByID(dr, "not hex"); err == nil {
		t.Fatal("a made-up id was taken")
	}
}
