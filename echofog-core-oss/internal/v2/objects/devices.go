package objects

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// DevicePrimary is Device.flags bit 0.
const DevicePrimary = 1

// Processing limits (objects.md §2.3: readers use the first N elements and ignore the rest).
const (
	maxDevices  = 16
	maxDevLabel = 32
	maxRevoked  = 64
)

// DeviceList is a verified echofog/devices/2 object (objects.md §6), signed by the account key.
type DeviceList struct {
	Env     *Envelope
	Body    *pb.DeviceList
	Account keys.AKey
	NodeID  [32]byte
	usable  []keys.AKey // device keys of the processed entries with a known tag that are not removed
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// invalidDevices reports a card whose embedded device list is missing, invalid or does not list
// the card's signer; the error matches both ErrInvalid and ErrDevices.
func invalidDevices(format string, args ...any) error {
	return fmt.Errorf("%w: %w: %s", ErrInvalid, ErrDevices, fmt.Sprintf(format, args...))
}

func expectLabel(e *Envelope, label string) error {
	if e.Label != label {
		return fmt.Errorf("%w: %q, want %q", ErrWrongLabel, e.Label, label)
	}
	return nil
}

// VerifyDeviceList verifies a device list.
func VerifyDeviceList(b []byte, now time.Time) (*DeviceList, error) {
	return verifyDeviceListAt(b, &now)
}

func verifyDeviceListAt(b []byte, now *time.Time) (*DeviceList, error) {
	e, err := verifyAt(b, now)
	if err != nil {
		return nil, err
	}
	if err := expectLabel(e, LabelDevices); err != nil {
		return nil, err
	}
	body := &pb.DeviceList{}
	if err := unmarshalCanonical(e.Body, body); err != nil {
		return nil, err
	}
	dl := &DeviceList{Env: e, Body: body, Account: e.Signer, NodeID: e.Signer.ID()}
	for i, r := range dl.Revoked() {
		if _, err := keys.Parse(r); err != nil && !errors.Is(err, keys.ErrUnknownAlg) {
			return nil, invalid("removed device %d: %v", i, err)
		}
	}
	if body.GetResetSeq() > e.Seq {
		return nil, invalid("reset_seq above seq")
	}
	for i, d := range body.GetDevices() {
		k, err := keys.Parse(d.GetKey())
		switch {
		case errors.Is(err, keys.ErrUnknownAlg):
			continue // unusable entry, not an error (registries.md §8)
		case err != nil:
			return nil, invalid("device %d: %v", i, err)
		case k.Alg() != keys.Ed25519:
			return nil, invalid("device %d: %s key", i, k.Alg())
		}
		if len(d.GetLabel()) > maxDevLabel {
			return nil, invalid("device %d: label longer than %d bytes", i, maxDevLabel)
		}
		if i < maxDevices && !dl.IsRevoked(k) {
			dl.usable = append(dl.usable, k)
		}
	}
	if err := verifySigned(dl); err != nil {
		return nil, err
	}
	return dl, nil
}

// VerifyKeptDeviceList verifies the signatures of a list and not its time: the list a reader accepted still says which
// devices the account had when its term has run out.
func VerifyKeptDeviceList(b []byte) (*DeviceList, error) { return verifyDeviceListAt(b, nil) }

// Devices returns the processed device entries (at most 16) that are not removed.
func (dl *DeviceList) Devices() []*pb.Device {
	d := dl.Body.GetDevices()
	if len(d) > maxDevices {
		d = d[:maxDevices]
	}
	if len(dl.Body.GetRevoked()) == 0 {
		return d
	}
	return slices.DeleteFunc(slices.Clone(d), func(x *pb.Device) bool { return dl.IsRevoked(x.GetKey()) })
}

// Revoked returns the keys of the devices the list removes (at most 64).
func (dl *DeviceList) Revoked() [][]byte {
	r := dl.Body.GetRevoked()
	if len(r) > maxRevoked {
		r = r[:maxRevoked]
	}
	return r
}

// IsRevoked reports that the list removes the device key k.
func (dl *DeviceList) IsRevoked(k keys.AKey) bool {
	return slices.ContainsFunc(dl.Revoked(), func(r []byte) bool { return bytes.Equal(r, k) })
}

// ResetSeq is the number of the last reset of the account's devices; 0: none.
func (dl *DeviceList) ResetSeq() uint64 { return dl.Body.GetResetSeq() }

// Contains reports whether the processed list contains the device key k.
func (dl *DeviceList) Contains(k keys.AKey) bool {
	for _, d := range dl.usable {
		if d.Equal(k) {
			return true
		}
	}
	return false
}

// HasDeviceBeyond reports whether the list holds a device that old does not.
func (dl *DeviceList) HasDeviceBeyond(old *DeviceList) bool {
	for _, d := range dl.usable {
		if !old.Contains(d) {
			return true
		}
	}
	return false
}

// SealDeviceList encodes and signs a device list with the account key.
func SealDeviceList(account *keys.Signer, seq, notAfter uint64, body *pb.DeviceList) ([]byte, error) {
	if len(body.GetRevoked()) > maxRevoked {
		return nil, invalid("%d removed devices in a list of at most %d", len(body.GetRevoked()), maxRevoked)
	}
	b, err := Marshal(body)
	if err != nil {
		return nil, err
	}
	env, err := Seal(LabelDevices, account, seq, notAfter, b)
	if err != nil {
		return nil, err
	}
	if _, err := verifyDeviceListAt(env, nil); err != nil {
		return nil, err
	}
	return env, nil
}

// VerifyCarriedDeviceList checks a list that comes inside a card, an introduction or a letter. The term of a list a
// device signed is not judged: only the primary device renews it, and a reader keeps what it accepted.
func VerifyCarriedDeviceList(b []byte, now time.Time) (*DeviceList, error) {
	return verifyCarriedAt(b, &now)
}

func verifyCarriedAt(b []byte, now *time.Time) (*DeviceList, error) {
	dl, err := VerifyKeptDeviceList(b)
	if err == nil && dl.By() == nil {
		return verifyDeviceListAt(b, now)
	}
	return dl, err
}
