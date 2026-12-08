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
		b, err := SignMemberLetter(device, devices, true, to, eph, kem, content)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	open := func(b []byte) (*Letter, error) { return OpenMemberLetter(b, to, eph, kem, time.Now(), nil, member) }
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
		_, err := SignMemberLetter(device, devices, true, to, eph, kem, fill(n, 8))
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
	// without the list a letter names it by hash: a receiver that holds it takes the letter, one that does not asks
	short, err := SignMemberLetter(device, devices, false, to, eph, kem, []byte("hello"))
	if err != nil {
		t.Fatalf("a letter without its list: %v", err)
	}
	var missing *MissingList
	if _, err = open(short); !errors.As(err, &missing) || !missing.Account.Equal(account.Public()) || len(missing.Hash) != 32 {
		t.Fatalf("a letter of a list nobody holds: %v", err)
	}
	unsigned := &MemberLetter{}
	if err := proto.Unmarshal(short, unsigned); err != nil {
		t.Fatal(err)
	}
	unsigned.Sig = nil
	forged, err := objects.Marshal(unsigned)
	if err != nil {
		t.Fatal(err)
	}
	_, err = open(forged)
	refused("an unsigned letter of an unknown list", err)
	holds := func(keys.AKey, []byte) []byte { return devices }
	if l, err := OpenMemberLetter(short, to, eph, kem, time.Now(), holds, member); err != nil || l.List != nil {
		t.Fatalf("a letter of a held list: %v", err)
	}
	_, err = open(change(func(m *MemberLetter) { m.DevicesHash = fill(32, 9) }))
	refused("a list that is not the one named", err)
	// another account lists the sender's device: the signature names the account, so the letter does not move
	both := func(*objects.DeviceList) bool { return true }
	_, err = OpenMemberLetter(change(func(m *MemberLetter) { m.Devices = deviceListFor(t, stranger, device.Public()) }), to, eph, kem, time.Now(), nil, both)
	refused("the list of another account", err)
	for what, f := range map[string]func() (*Letter, error){
		"another recipient": func() (*Letter, error) { return OpenMemberLetter(good, eph, eph, kem, time.Now(), nil, member) },
		"another eph":       func() (*Letter, error) { return OpenMemberLetter(good, to, to, kem, time.Now(), nil, member) },
		"another kem": func() (*Letter, error) {
			return OpenMemberLetter(good, to, eph, fill(KEMCiphertextLen, 9), time.Now(), nil, member)
		},
		"no kem": func() (*Letter, error) { return OpenMemberLetter(good, to, eph, nil, time.Now(), nil, member) },
		"an expired list": func() (*Letter, error) {
			return OpenMemberLetter(good, to, eph, kem, time.Now().Add(48*time.Hour), nil, member)
		},
		"not a member": func() (*Letter, error) {
			return OpenMemberLetter(good, to, eph, kem, time.Now(), nil, func(*objects.DeviceList) bool { return false })
		},
		"no membership check": func() (*Letter, error) { return OpenMemberLetter(good, to, eph, kem, time.Now(), nil, nil) },
	} {
		_, err := f()
		refused(what, err)
	}
}
