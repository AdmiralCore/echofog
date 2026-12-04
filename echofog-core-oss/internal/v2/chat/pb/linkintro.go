package chatpb

import (
	"crypto/sha256"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// CardHashLabel is the domain of the hash of a version of an account card.
const CardHashLabel = "echofog/card-hash"

// CardHash names a version of an account card by its device list and its anchors (the envelopes as
// carried). Prekeys are left out: they change every week and change no address.
func CardHash(devices, anchors []byte) []byte {
	h := sha256.New()
	h.Write([]byte(CardHashLabel))
	h.Write(devices)
	h.Write(anchors)
	return h.Sum(nil)[:CardHashLen]
}

// ParseLinkIntro parses the parameter i of a link and checks its shape; the signatures and their
// binding to the card of the link are the reader's to check.
func ParseLinkIntro(b []byte) (*LinkIntro, error) {
	if len(b) > objects.MaxLinkIntro {
		return nil, invalid("link intro of %d bytes", len(b))
	}
	in := &LinkIntro{}
	if err := proto.Unmarshal(b, in); err != nil {
		return nil, invalid("link intro: %v", err)
	}
	for _, e := range []struct {
		b   []byte
		max int
	}{{in.GetDevices(), MaxIntro}, {in.GetPrekeys(), MaxIntro}, {in.GetAnchors(), MaxIntroAnchors}} {
		if len(e.b) == 0 || len(e.b) > e.max {
			return nil, invalid("link intro object of %d bytes", len(e.b))
		}
	}
	if err := checkQueueRef(in.GetQueue(), QueueRole_QUEUE_ROLE_LINK); err != nil {
		return nil, err
	}
	return in, nil
}
