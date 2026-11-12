package chatpb

import "errors"

// This file is the Go side of docs/protocol/v2/doodles.md: the optional drawing a chat message
// carries in PersonalMessageProto.metadata under the "doodle" key. The proto itself is unchanged:
// metadata is an ordinary string, and a client that does not know the key shows the text.

const (
	// DoodleVersion is the only format version this code understands.
	DoodleVersion = 1

	// The fixed drawing grid of §2.
	DoodleGridW = 1024
	DoodleGridH = 768

	// DoodleMaxMeta is the inline budget of the whole metadata string (§1). A bigger drawing is
	// sent as a file and referenced with ref.
	DoodleMaxMeta = 4096

	// The limits of §7.
	DoodleMaxLayers      = 8
	DoodleMaxStrokes     = 64
	DoodleMaxStrokePoint = 512
	DoodleMaxPoints      = 2048
	DoodleMaxWidth       = 64
	DoodleMaxColor       = 11
	DoodleMaxTime        = 300000 // ms
)

// ErrDoodle is a malformed drawing or one over a limit. A sender refuses to send it; a reader
// treats the message as plain text.
var ErrDoodle = errors.New("bad drawing")

// DoodlePoint is one sample of a stroke: time, grid coordinates and pressure (128 when the device
// has no pressure sensor).
type DoodlePoint struct {
	T        int64
	X, Y     int
	Pressure int
}

// DoodleStroke is one continuous line of a layer. P is the delta-encoded list of points (§4).
type DoodleStroke struct {
	T    int64  `json:"t"`
	W    int    `json:"w"`
	C    int    `json:"c"`
	Tool string `json:"tool,omitempty"`
	P    string `json:"p"`
}

// DoodleRef names a file that holds a drawing too big for the inline budget (§6).
type DoodleRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	Root string `json:"root"`
}

// Doodle is one layer of a drawing.
type Doodle struct {
	V       int            `json:"v"`
	Base    string         `json:"base,omitempty"`
	Layer   int            `json:"layer"`
	Strokes []DoodleStroke `json:"strokes,omitempty"`
	Ref     *DoodleRef     `json:"ref,omitempty"`
}

// DoodleLayer is one layer of a chain together with the message that carries it.
type DoodleLayer struct {
	ID     string
	Doodle *Doodle
}

// ParseDoodleMetadata reads the optional drawing out of a metadata string. ok is false when there
// is no doodle member at all: such metadata is ordinary text for a chat client, not an error.
func ParseDoodleMetadata(meta string) (d *Doodle, ok bool, err error) {
	return nil, false, nil
}

// ValidateDoodle checks one layer against docs/protocol/v2/doodles.md §7. metaLen is the length of
// the metadata string that carries it.
func ValidateDoodle(d *Doodle, metaLen int) error {
	return nil
}

// EncodeDoodlePoints turns points into the delta-encoded base64url string of §4.
func EncodeDoodlePoints(points []DoodlePoint) string {
	return ""
}

// DecodeDoodlePoints reads the delta-encoded string of §4.
func DecodeDoodlePoints(p string) ([]DoodlePoint, error) {
	return nil, nil
}

// OrderDoodleLayers returns the layers of one drawing in the order of §5: layer ascending, then
// message id ascending. It does not change its input.
func OrderDoodleLayers(in []DoodleLayer) []DoodleLayer {
	return in
}
