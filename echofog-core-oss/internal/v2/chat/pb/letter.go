package chatpb

import (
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
	maxLetterDevices = 6144
)

// Letter is an accepted letter: who sent it, from which device, and its content, not yet parsed.
type Letter struct {
	Devices *objects.DeviceList
	Device  keys.AKey
	Content []byte
}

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

// SignMemberLetter builds a letter for the box sealed to the node to with eph and kem.
func SignMemberLetter(device *keys.Signer, devices []byte, to, eph [32]byte, kem, content []byte) ([]byte, error) {
	if n := len(content); n < 1 || n > MaxLetterContent {
		return nil, invalid("letter content of %d bytes", n)
	}
	if len(kem) != KEMCiphertextLen {
		return nil, invalid("kem ciphertext of %d bytes", len(kem))
	}
	dl, err := objects.VerifyDeviceList(devices, time.Now())
	if err != nil || !dl.Contains(device.Public()) {
		return nil, invalid("the device list does not name the signing device")
	}
	sig := device.Sign(letterSigned(dl.Account, device.Public(), to, eph, kem, content))
	letter := &MemberLetter{Devices: devices, Device: device.Public(), Content: content, Sig: sig}
	steps := InnerClasses[slices.Index(InnerClasses, MemberLetterFloor):]
	out, err := padTo(letter, func(p []byte) { letter.Pad = p }, steps)
	if errors.Is(err, ErrTooLarge) {
		return objects.Marshal(letter)
	}
	return out, err
}

// OpenMemberLetter checks a letter taken from the box that was sealed to the node to with eph and
// kem. member says, by the receiver's copy of the space log, whether the account of the device list
// is a member that may still use the device. The content is returned only after every check, and
// nothing of it is read here.
func OpenMemberLetter(b []byte, to, eph [32]byte, kem []byte, now time.Time, member func(*objects.DeviceList) bool) (*Letter, error) {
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
	dl, err := objects.VerifyDeviceList(m.GetDevices(), now)
	if err != nil {
		return nil, invalid("member letter: %v", err)
	}
	device, err := keys.ParseKind(m.GetDevice(), keys.Ed25519)
	if err != nil || !dl.Contains(device) {
		return nil, invalid("member letter from a device the list does not name")
	}
	if err := keys.Verify(device, letterSigned(dl.Account, device, to, eph, kem, m.GetContent()), m.GetSig()); err != nil {
		return nil, invalid("member letter signature")
	}
	if member == nil || !member(dl) {
		return nil, invalid("member letter of an account that is not a member")
	}
	return &Letter{Devices: dl, Device: device, Content: m.GetContent()}, nil
}
