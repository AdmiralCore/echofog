package chatpb

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// This file is the Go side of docs/protocol/v2/doodles.md: the optional drawing a chat message
// carries in convlog.MsgBody.metadata under the "doodle" key (a MSG event in
// PersonalMessageProto.conv_event). The proto itself is unchanged: metadata is an ordinary string,
// and a client that does not know the key shows the text.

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

	// maxVarintBytes bounds an unsigned LEB128 value at 2^63-1.
	maxVarintBytes = 10
)

var (
	// ErrDoodle is a malformed drawing or one over a limit. A sender refuses to send it; a reader
	// treats the message as plain text.
	ErrDoodle = errors.New("bad drawing")
	// ErrDoodleBase is a layer whose original is missing, is not a drawing, or is itself a layer.
	ErrDoodleBase = errors.New("drawing: no original to add a layer to")
)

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
// is no doodle member at all: such metadata is ordinary text for a chat client, not an error. A
// block that is there but cannot be used also answers ok=false, with ErrDoodle, so a reader shows
// the text instead of the drawing.
func ParseDoodleMetadata(meta string) (d *Doodle, ok bool, err error) {
	if strings.TrimSpace(meta) == "" {
		return nil, false, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(meta), &top); err != nil {
		return nil, false, nil // not JSON at all: ordinary text metadata
	}
	raw, found := top["doodle"]
	if !found || string(raw) == "null" {
		return nil, false, nil
	}
	var out Doodle
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, false, ErrDoodle
	}
	if err := ValidateDoodle(&out, len(meta)); err != nil {
		return nil, false, err
	}
	return &out, true, nil
}

// ValidateDoodle checks one layer against docs/protocol/v2/doodles.md §7. metaLen is the length of
// the metadata string that carries it.
func ValidateDoodle(d *Doodle, metaLen int) error {
	if d == nil || metaLen > DoodleMaxMeta {
		return ErrDoodle
	}
	if d.V != DoodleVersion || d.Layer < 0 || d.Layer >= DoodleMaxLayers {
		return ErrDoodle
	}
	if d.Layer == 0 {
		if d.Base != "" {
			return ErrDoodle
		}
	} else if !isHex32(d.Base) {
		return ErrDoodle
	}
	if d.Ref != nil {
		if len(d.Strokes) > 0 || d.Ref.ID == "" || d.Ref.Name == "" || len(d.Ref.Name) > 64 ||
			d.Ref.Size <= 0 || !isHexEven(d.Ref.Root) {
			return ErrDoodle
		}
		return nil
	}
	if len(d.Strokes) == 0 || len(d.Strokes) > DoodleMaxStrokes {
		return ErrDoodle
	}
	total := 0
	for i := range d.Strokes {
		s := &d.Strokes[i]
		if s.T < 0 || s.T > DoodleMaxTime || s.W < 1 || s.W > DoodleMaxWidth ||
			s.C < 0 || s.C > DoodleMaxColor {
			return ErrDoodle
		}
		if s.Tool != "" && s.Tool != "pen" && s.Tool != "eraser" {
			return ErrDoodle
		}
		pts, err := DecodeDoodlePoints(s.P)
		if err != nil || len(pts) == 0 || len(pts) > DoodleMaxStrokePoint {
			return ErrDoodle
		}
		if pts[0].T != s.T {
			return ErrDoodle
		}
		total += len(pts)
		if total > DoodleMaxPoints {
			return ErrDoodle
		}
	}
	return nil
}

// isHex32: an event id: 32 lowercase hex characters.
func isHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// isHexEven: an even number of hex characters (the Merkle root of a file).
func isHexEven(s string) bool {
	if s == "" || len(s)%2 != 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// EncodeDoodlePoints turns points into the delta-encoded base64url string of §4.
func EncodeDoodlePoints(points []DoodlePoint) string {
	if len(points) == 0 {
		return ""
	}
	var buf []byte
	var prev DoodlePoint
	for i, p := range points {
		var vals [4]int64
		if i == 0 {
			vals = [4]int64{p.T, int64(p.X), int64(p.Y), int64(p.Pressure)}
		} else {
			vals = [4]int64{p.T - prev.T, int64(p.X - prev.X), int64(p.Y - prev.Y), int64(p.Pressure - prev.Pressure)}
		}
		for _, v := range vals {
			buf = appendVarint(buf, zigzag(v))
		}
		prev = p
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// DecodeDoodlePoints reads the delta-encoded string of §4. It checks the shape of the string and
// the ranges of the points, so a decoder cannot be made to produce a point outside the grid.
func DecodeDoodlePoints(p string) ([]DoodlePoint, error) {
	return DecodePoints(p, DoodleGridW, DoodleGridH, DoodleMaxStrokePoint, DoodleMaxTime)
}

// DecodePoints is DecodeDoodlePoints for another grid and other limits: the same delta encoding, the
// points inside gridW x gridH, at most maxPoints of them and none later than maxT milliseconds. The
// scrawls over a stream (call-scrawls.md) read their segments with it, on the grid of a video frame.
func DecodePoints(p string, gridW, gridH, maxPoints int, maxT int64) ([]DoodlePoint, error) {
	if p == "" {
		return nil, nil
	}
	buf, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil || base64.RawURLEncoding.EncodeToString(buf) != p {
		return nil, ErrDoodle
	}
	var out []DoodlePoint
	var prev DoodlePoint
	for len(buf) > 0 {
		var vals [4]int64
		for i := range vals {
			u, n := readVarint(buf)
			if n <= 0 {
				return nil, ErrDoodle
			}
			buf = buf[n:]
			vals[i] = unzigzag(u)
		}
		var pt DoodlePoint
		// Add and check in int64: narrowing to int first lets a 32-bit build wrap 2^32+5 into 5
		// and accept a point that amd64 refuses.
		var t, x, y, pressure int64
		if len(out) == 0 {
			t, x, y, pressure = vals[0], vals[1], vals[2], vals[3]
		} else {
			t = prev.T + vals[0]
			x = int64(prev.X) + vals[1]
			y = int64(prev.Y) + vals[2]
			pressure = int64(prev.Pressure) + vals[3]
		}
		if vals[0] < 0 && len(out) > 0 {
			return nil, ErrDoodle // time never goes back
		}
		if t < 0 || t > maxT || x < 0 || x >= int64(gridW) ||
			y < 0 || y >= int64(gridH) || pressure < 0 || pressure > 255 {
			return nil, ErrDoodle
		}
		pt = DoodlePoint{T: t, X: int(x), Y: int(y), Pressure: int(pressure)}
		if len(out) > 0 && pt.T < prev.T {
			return nil, ErrDoodle
		}
		out = append(out, pt)
		prev = pt
		if len(out) > maxPoints {
			return nil, ErrDoodle
		}
	}
	return out, nil
}

func zigzag(v int64) uint64 { return uint64(v<<1) ^ uint64(v>>63) }

func unzigzag(u uint64) int64 { return int64(u>>1) ^ -int64(u&1) }

func appendVarint(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

// readVarint returns the value and the number of bytes it took; n=0 means a broken varint.
func readVarint(buf []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(buf) && i < maxVarintBytes; i++ {
		b := buf[i]
		if i == maxVarintBytes-1 && b > 1 {
			return 0, 0 // above 2^63-1
		}
		v |= uint64(b&0x7f) << (7 * uint(i))
		if b&0x80 == 0 {
			if i > 0 && b == 0 {
				return 0, 0 // not the shortest form
			}
			return v, i + 1
		}
	}
	return 0, 0
}

// OrderDoodleLayers returns the layers of one drawing in the order of §5: layer ascending, then
// message id ascending. It does not change its input.
func OrderDoodleLayers(in []DoodleLayer) []DoodleLayer {
	out := make([]DoodleLayer, len(in))
	copy(out, in)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		la, lb := 0, 0
		if a.Doodle != nil {
			la = a.Doodle.Layer
		}
		if b.Doodle != nil {
			lb = b.Doodle.Layer
		}
		if la != lb {
			return la < lb
		}
		return a.ID < b.ID
	})
	return out
}
