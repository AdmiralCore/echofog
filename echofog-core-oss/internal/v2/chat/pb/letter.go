package chatpb

import (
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

// SignMemberLetter builds a letter for the box sealed to the node to with eph and kem.
func SignMemberLetter(device *keys.Signer, devices []byte, to, eph [32]byte, kem, content []byte) ([]byte, error) {
	return nil, invalid("member letters are not implemented")
}

// OpenMemberLetter checks a letter taken from a box.
func OpenMemberLetter(b []byte, to, eph [32]byte, kem []byte, now time.Time, member func(*objects.DeviceList) bool) (*Letter, error) {
	return nil, invalid("member letters are not implemented")
}
