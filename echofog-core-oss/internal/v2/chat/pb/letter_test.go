package chatpb

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	opb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

func letterSigner(t *testing.T, n byte) *keys.Signer {
	t.Helper()
	s, err := keys.NewEd25519Signer(fill(32, n))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func deviceListFor(t *testing.T, account *keys.Signer, device keys.AKey) []byte {
	t.Helper()
	now := uint64(time.Now().Unix())
	b, err := objects.SealDeviceList(account, 1, now+86400, &opb.DeviceList{Devices: []*opb.Device{{Key: device, Added: now, Flags: objects.DevicePrimary}}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Every label that a letter to a member of a space is bound to is in the registry.
func TestMemberLetterLabelIsRegistered(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "docs", "protocol", "v2", "registries.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), "| `"+MemberLetterLabel+"` |") {
		t.Errorf("registries.md does not list %s", MemberLetterLabel)
	}
}

func TestMemberLetter(t *testing.T) {
	account, device := letterSigner(t, 1), letterSigner(t, 2)
	stranger, strangerDevice := letterSigner(t, 3), letterSigner(t, 4)
	devices := deviceListFor(t, account, device.Public())
	var to, eph [32]byte
	to[0], eph[0] = 5, 6
	kem := fill(KEMCiphertextLen, 7)
	member := func(dl *objects.DeviceList) bool { return dl.Account.Equal(account.Public()) }
	sign := func(content []byte) []byte {
		b, err := SignMemberLetter(device, devices, to, eph, kem, content)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	open := func(b []byte) (*Letter, error) { return OpenMemberLetter(b, to, eph, kem, time.Now(), member) }
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", what, err)
		}
	}

	for _, n := range []int{1, MaxLetterContent} {
		l, err := open(sign(fill(n, 8)))
		if err != nil || !bytes.Equal(l.Content, fill(n, 8)) || !l.Device.Equal(device.Public()) || !l.Devices.Account.Equal(account.Public()) {
			t.Fatalf("a letter of %d bytes: %v", n, err)
		}
	}
	for _, n := range []int{0, MaxLetterContent + 1} {
		_, err := SignMemberLetter(device, devices, to, eph, kem, fill(n, 8))
		refused("signing content of a wrong length", err)
	}

	good := sign([]byte("hello"))
	change := func(f func(m *MemberLetter)) []byte {
		m := &MemberLetter{}
		if err := proto.Unmarshal(good, m); err != nil {
			t.Fatal(err)
		}
		f(m)
		b, err := objects.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	_, err := open(change(func(m *MemberLetter) { m.Content = []byte("other") }))
	refused("changed content", err)
	_, err = open(change(func(m *MemberLetter) { m.Content = fill(MaxLetterContent+1, 1) }))
	refused("content above the limit", err)
	_, err = open(change(func(m *MemberLetter) { m.Sig = strangerDevice.Sign([]byte("hello")) }))
	refused("a signature of another key", err)
	_, err = open(change(func(m *MemberLetter) { m.Device = strangerDevice.Public() }))
	refused("a device the list does not name", err)
	// another account lists the sender's device: the signature names the account, so the letter does not move
	both := func(*objects.DeviceList) bool { return true }
	_, err = OpenMemberLetter(change(func(m *MemberLetter) { m.Devices = deviceListFor(t, stranger, device.Public()) }), to, eph, kem, time.Now(), both)
	refused("the list of another account", err)
	for what, f := range map[string]func() (*Letter, error){
		"another recipient": func() (*Letter, error) { return OpenMemberLetter(good, eph, eph, kem, time.Now(), member) },
		"another eph":       func() (*Letter, error) { return OpenMemberLetter(good, to, to, kem, time.Now(), member) },
		"another kem": func() (*Letter, error) {
			return OpenMemberLetter(good, to, eph, fill(KEMCiphertextLen, 9), time.Now(), member)
		},
		"no kem": func() (*Letter, error) { return OpenMemberLetter(good, to, eph, nil, time.Now(), member) },
		"an expired list": func() (*Letter, error) {
			return OpenMemberLetter(good, to, eph, kem, time.Now().Add(48*time.Hour), member)
		},
		"not a member": func() (*Letter, error) {
			return OpenMemberLetter(good, to, eph, kem, time.Now(), func(*objects.DeviceList) bool { return false })
		},
		"no membership check": func() (*Letter, error) { return OpenMemberLetter(good, to, eph, kem, time.Now(), nil) },
	} {
		_, err := f()
		refused(what, err)
	}
}
