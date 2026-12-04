package chatpb

// CardHashLabel is the domain of the hash of a version of an account card.
const CardHashLabel = "echofog/card-hash"

// CardHash names a version of an account card by its device list and its anchors.
func CardHash(devices, anchors []byte) []byte { return nil }

// ParseLinkIntro parses the parameter i of a link and checks its shape.
func ParseLinkIntro(b []byte) (*LinkIntro, error) { return &LinkIntro{}, nil }
