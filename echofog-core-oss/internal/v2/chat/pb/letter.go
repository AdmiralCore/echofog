package chatpb

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The letter to a member of a space (services.md 4.2.2): what the box of a SealedEnvelope with a kem
// holds. The sender is proved by a signature of its device key over the content and over everything
// that ties the box to its recipient; the device is proved by the sender's device list.
const (
	// MemberLetterLabel starts the bytes the device key signs.
	MemberLetterLabel = "echofog/chat2/member-letter"
	// MaxLetterContent bounds the content of a letter.
	MaxLetterContent = 49152
	// maxLetterDevices is the size limit of a devices/2 object.
	maxLetterDevices = objects.MaxDevicesEnvelope
)

// Letter is an accepted letter: who sent it, from which device, and its content, not yet parsed.
type Letter struct {
	Devices *objects.DeviceList
	Device  keys.AKey
	Content []byte
	// List is the devices/2 envelope the letter carried whole, nil when it named it by hash.
	List []byte
}

// MissingList is the refusal of a letter that names by hash a list the receiver has not got: nothing in it is
// proved yet.
type MissingList struct {
	Account keys.AKey
	Device  keys.AKey // the key the letter is signed with
	Hash    []byte
	Seq     uint64 // of the list, as the letter says
}

func (m *MissingList) Error() string { return "chatpb: the device list of the letter is not known" }

// letterSigned is what the device key signs; every part before the content has a fixed length.
func letterSigned(account, device keys.AKey, to, eph [32]byte, kem, content []byte) []byte {
	sum := sha256.Sum256(kem)
	b := append([]byte(MemberLetterLabel), account...)
	b = append(b, device...)
	b = append(b, to[:]...)
	b = append(b, eph[:]...)
	b = append(b, sum[:]...)
	return append(b, content...)
}

// SignMemberLetter builds a letter for the box sealed to the node to with eph and kem. devices is the list of
// the sender, which the letter carries whole only with whole, and names by hash otherwise.
func SignMemberLetter(device *keys.Signer, devices []byte, whole bool, to, eph [32]byte, kem, content []byte) ([]byte, error) {
	if n := len(content); n < 1 || n > MaxLetterContent {
		return nil, invalid("letter content of %d bytes", n)
	}
	if len(kem) != KEMCiphertextLen {
		return nil, invalid("kem ciphertext of %d bytes", len(kem))
	}
	dl, err := objects.VerifyCarriedDeviceList(devices, time.Now())
	if err != nil || !dl.Contains(device.Public()) {
		return nil, invalid("the device list does not name the signing device")
	}
	sig := device.Sign(letterSigned(dl.Account, device.Public(), to, eph, kem, content))
	sum := sha256.Sum256(devices)
	letter := &MemberLetter{Device: device.Public(), Content: content, Sig: sig, Account: dl.Account, DevicesHash: sum[:], DevicesSeq: dl.Env.Seq}
	if whole {
		letter.Devices = devices
	}
	steps := InnerClasses[slices.Index(InnerClasses, MemberLetterFloor):]
	out, err := padTo(letter, func(p []byte) { letter.Pad = p }, steps)
	if errors.Is(err, ErrTooLarge) {
		return objects.Marshal(letter)
	}
	return out, err
}

// OpenMemberLetter checks a letter taken from the box that was sealed to the node to with eph and
// kem. held is the list of an account with a hash, for a letter that does not carry it: with none the letter is
// refused with a MissingList. member says, by the receiver's copy of the space log, whether the account of the device list
// is a member that may still use the device. The content is returned only after every check, and
// nothing of it is read here.
func OpenMemberLetter(b []byte, to, eph [32]byte, kem []byte, now time.Time, held func(account keys.AKey, hash []byte) []byte, member func(*objects.DeviceList) bool) (*Letter, error) {
	if len(b) > MaxEnvelope || len(kem) != KEMCiphertextLen {
		return nil, invalid("member letter of a wrong size")
	}
	m := &MemberLetter{}
	if err := parse(b, m); err != nil {
		return nil, err
	}
	if n := len(m.GetContent()); n < 1 || n > MaxLetterContent || len(m.GetDevices()) > maxLetterDevices {
		return nil, invalid("member letter with parts of a wrong size")
	}
	account, err := keys.ParseKind(m.GetAccount(), keys.Ed25519)
	if err != nil || len(m.GetDevicesHash()) != sha256.Size {
		return nil, invalid("member letter without its account or the hash of its list")
	}
	device, err := keys.ParseKind(m.GetDevice(), keys.Ed25519)
	if err != nil {
		return nil, invalid("member letter without the key of its device")
	}
	// all that can be checked without the list is checked first: a letter that is not signed never waits for one
	if err := keys.Verify(device, letterSigned(account, device, to, eph, kem, m.GetContent()), m.GetSig()); err != nil {
		return nil, invalid("member letter signature")
	}
	list := m.GetDevices()
	if len(list) == 0 {
		if held != nil {
			list = held(account, m.GetDevicesHash())
		}
		if list == nil {
			return nil, &MissingList{Account: account, Device: device, Hash: m.GetDevicesHash(), Seq: m.GetDevicesSeq()}
		}
	}
	if sum := sha256.Sum256(list); !bytes.Equal(sum[:], m.GetDevicesHash()) {
		return nil, invalid("member letter with a list that is not the one it names")
	}
	dl, err := objects.VerifyCarriedDeviceList(list, now)
	if err != nil || !bytes.Equal(dl.Account, account) {
		return nil, invalid("member letter: its device list: %v", err)
	}
	if !dl.Contains(device) {
		return nil, invalid("member letter from a device the list does not name")
	}
	if member == nil || !member(dl) {
		return nil, invalid("member letter of an account that is not a member")
	}
	letter := &Letter{Devices: dl, Device: device, Content: m.GetContent()}
	if len(m.GetDevices()) > 0 {
		letter.List = list
	}
	return letter, nil
}
