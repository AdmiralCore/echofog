package chatpb

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func doodlePoints(n int) []DoodlePoint {
	out := make([]DoodlePoint, n)
	for i := range out {
		out[i] = DoodlePoint{T: int64(i), X: (i * 7) % DoodleGridW, Y: (i * 11) % DoodleGridH, Pressure: 128}
	}
	return out
}

// validDoodle builds a layer that every check accepts; tests change one thing at a time.
func validDoodle(t *testing.T) *Doodle {
	t.Helper()
	return &Doodle{
		V:     DoodleVersion,
		Layer: 0,
		Strokes: []DoodleStroke{{
			T: 0, W: 8, C: 3, Tool: "pen", P: EncodeDoodlePoints(doodlePoints(8)),
		}},
	}
}

func doodleMeta(t *testing.T, d *Doodle) string {
	t.Helper()
	raw, err := json.Marshal(struct {
		Doodle *Doodle `json:"doodle"`
	}{d})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// encodeRawPoints writes the points exactly as the decoder reads them, without the encoder's
// int sizes: a test can then name a value no 32-bit int can hold.
func encodeRawPoints(groups ...[4]int64) string {
	var buf []byte
	for _, g := range groups {
		for _, v := range g {
			buf = appendVarint(buf, zigzag(v))
		}
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func TestDoodleDecoderChecksRangesBeforeNarrowing(t *testing.T) {
	// A delta of 2^32+5 is a legal varint and far outside the grid. A decoder that narrows it to
	// int before the range check sees 5 on a 32-bit build and accepts the point; amd64 refuses it.
	// Both builds must refuse (README 4: linux/386 and linux/arm are built and run).
	over := int64(1)<<32 + 5
	cases := []struct {
		name string
		p    string
	}{
		{"delta x past the 32-bit boundary", encodeRawPoints([4]int64{0, 0, 0, 128}, [4]int64{0, over, 0, 0})},
		{"absolute x past the 32-bit boundary", encodeRawPoints([4]int64{0, over, 0, 128})},
		{"absolute y past the 32-bit boundary", encodeRawPoints([4]int64{0, 0, over, 128})},
		{"delta pressure past the 32-bit boundary", encodeRawPoints([4]int64{0, 1, 1, 128}, [4]int64{0, 0, 0, over})},
		{"x just outside the grid", encodeRawPoints([4]int64{0, DoodleGridW, 0, 128})},
		{"y just outside the grid", encodeRawPoints([4]int64{0, 0, DoodleGridH, 128})},
		{"x negative", encodeRawPoints([4]int64{0, -1, 0, 128})},
		{"time past the limit", encodeRawPoints([4]int64{DoodleMaxTime + 1, 0, 0, 128})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := DecodeDoodlePoints(c.p); err == nil {
				t.Fatalf("accepted %s: %q", c.name, c.p)
			}
		})
	}
	// the far corner of the grid is still inside it
	ok := encodeRawPoints([4]int64{0, 0, 0, 128}, [4]int64{0, DoodleGridW - 1, DoodleGridH - 1, 127})
	if _, err := DecodeDoodlePoints(ok); err != nil {
		t.Fatalf("rejected the far corner of the grid: %v", err)
	}
}

func TestDoodlePointsRoundTrip(t *testing.T) {
	// the example of docs/protocol/v2/doodles.md §10: the encoder and the document agree
	doc := EncodeDoodlePoints([]DoodlePoint{{T: 0, X: 8, Y: 0, Pressure: 128}, {T: 1, X: 32, Y: 0, Pressure: 128}})
	if doc != "ABAAgAICMAAA" {
		t.Fatalf("the documented vector is %q, got %q", "ABAAgAICMAAA", doc)
	}
	cases := [][]DoodlePoint{
		{{T: 0, X: 0, Y: 0, Pressure: 0}},
		{{T: 0, X: 8, Y: 0, Pressure: 128}, {T: 1, X: 32, Y: 0, Pressure: 128}},
		{{T: 5, X: 1000, Y: 700, Pressure: 255}, {T: 5, X: 900, Y: 600, Pressure: 1}, {T: 9000, X: 0, Y: 0, Pressure: 128}},
	}
	for _, want := range cases {
		got, err := DecodeDoodlePoints(EncodeDoodlePoints(want))
		if err != nil {
			t.Fatalf("decode %v: %v", want, err)
		}
		if len(got) != len(want) {
			t.Fatalf("got %d points, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("point %d: got %+v, want %+v", i, got[i], want[i])
			}
		}
	}
	for _, bad := range []string{"", "!", "AAAA", "ABAAgAICMAA", strings.Repeat("A", 100)} {
		if _, err := DecodeDoodlePoints(bad); err == nil && bad != "" {
			t.Errorf("DecodeDoodlePoints(%q) accepted a malformed string", bad)
		}
	}
}

func TestDoodleMetadataUnknownIsText(t *testing.T) {
	for _, meta := range []string{
		"",
		`{"tone":"shout"}`,
		`fogcall2:{"v":1}`,
		`{"doodle":null}`,
		`not json at all`,
		`{"doodle":`,
	} {
		d, ok, err := ParseDoodleMetadata(meta)
		if err != nil || ok || d != nil {
			t.Errorf("ParseDoodleMetadata(%q) = %+v, %v, %v; want no drawing, no error", meta, d, ok, err)
		}
	}
}

func TestDoodleMetadataReadsAndValidates(t *testing.T) {
	d := validDoodle(t)
	meta := doodleMeta(t, d)
	got, ok, err := ParseDoodleMetadata(meta)
	if err != nil || !ok || got == nil {
		t.Fatalf("ParseDoodleMetadata: %+v, %v, %v", got, ok, err)
	}
	if got.Layer != 0 || got.V != DoodleVersion || len(got.Strokes) != 1 {
		t.Fatalf("parsed %+v", got)
	}
	// unknown members around the block are allowed: a later feature can share the field
	if _, ok, err := ParseDoodleMetadata(`{"tone":"shout",` + meta[1:]); err != nil || !ok {
		t.Fatalf("extra top-level member rejected: %v %v", ok, err)
	}
	// an edit names the original
	edit := validDoodle(t)
	edit.Base = strings.Repeat("a1", 16)
	edit.Layer = 2
	if _, ok, err := ParseDoodleMetadata(doodleMeta(t, edit)); err != nil || !ok {
		t.Fatalf("valid layer rejected: %v %v", ok, err)
	}
}

func TestDoodleLimits(t *testing.T) {
	many := func(n int) []DoodleStroke {
		out := make([]DoodleStroke, n)
		for i := range out {
			out[i] = DoodleStroke{T: int64(i), W: 4, C: 1, P: EncodeDoodlePoints(doodlePoints(1))}
		}
		return out
	}
	long := func(n int) []DoodleStroke {
		return []DoodleStroke{{T: 0, W: 4, C: 1, P: EncodeDoodlePoints(doodlePoints(n))}}
	}
	base := strings.Repeat("a1", 16)
	cases := []struct {
		name string
		d    *Doodle
		meta string // overrides the encoded metadata when set
	}{
		{"version", &Doodle{V: 2, Strokes: validDoodle(t).Strokes}, ""},
		{"layer too high", &Doodle{V: 1, Base: base, Layer: DoodleMaxLayers, Strokes: validDoodle(t).Strokes}, ""},
		{"base on original", &Doodle{V: 1, Base: base, Layer: 0, Strokes: validDoodle(t).Strokes}, ""},
		{"no base on edit", &Doodle{V: 1, Layer: 1, Strokes: validDoodle(t).Strokes}, ""},
		{"base not hex", &Doodle{V: 1, Base: strings.Repeat("zz", 16), Layer: 1, Strokes: validDoodle(t).Strokes}, ""},
		{"too many strokes", &Doodle{V: 1, Strokes: many(DoodleMaxStrokes + 1)}, ""},
		{"too many points in a stroke", &Doodle{V: 1, Strokes: long(DoodleMaxStrokePoint + 1)}, ""},
		{"too many points in a layer", &Doodle{V: 1, Strokes: []DoodleStroke{
			{T: 0, W: 4, C: 1, P: EncodeDoodlePoints(doodlePoints(DoodleMaxStrokePoint))},
			{T: 1, W: 4, C: 1, P: EncodeDoodlePoints(doodlePoints(DoodleMaxStrokePoint))},
			{T: 2, W: 4, C: 1, P: EncodeDoodlePoints(doodlePoints(DoodleMaxStrokePoint))},
			{T: 3, W: 4, C: 1, P: EncodeDoodlePoints(doodlePoints(DoodleMaxStrokePoint))},
			{T: 4, W: 4, C: 1, P: EncodeDoodlePoints(doodlePoints(1))},
		}}, ""},
		{"x out of grid", &Doodle{V: 1, Strokes: []DoodleStroke{{T: 0, W: 4, C: 1, P: EncodeDoodlePoints([]DoodlePoint{{T: 0, X: DoodleGridW, Y: 0, Pressure: 128}})}}}, ""},
		{"y out of grid", &Doodle{V: 1, Strokes: []DoodleStroke{{T: 0, W: 4, C: 1, P: EncodeDoodlePoints([]DoodlePoint{{T: 0, X: 0, Y: -1, Pressure: 128}})}}}, ""},
		{"colour", &Doodle{V: 1, Strokes: []DoodleStroke{{T: 0, W: 4, C: DoodleMaxColor + 1, P: EncodeDoodlePoints(doodlePoints(1))}}}, ""},
		{"width", &Doodle{V: 1, Strokes: []DoodleStroke{{T: 0, W: 0, C: 1, P: EncodeDoodlePoints(doodlePoints(1))}}}, ""},
		{"tool", &Doodle{V: 1, Strokes: []DoodleStroke{{T: 0, W: 4, C: 1, Tool: "spray", P: EncodeDoodlePoints(doodlePoints(1))}}}, ""},
		{"stroke time", &Doodle{V: 1, Strokes: []DoodleStroke{{T: DoodleMaxTime + 1, W: 4, C: 1, P: EncodeDoodlePoints(doodlePoints(1))}}}, ""},
		{"points not monotonic", &Doodle{V: 1, Strokes: []DoodleStroke{{T: 0, W: 4, C: 1, P: EncodeDoodlePoints([]DoodlePoint{{T: 5, X: 1, Y: 1, Pressure: 128}, {T: 4, X: 2, Y: 2, Pressure: 128}})}}}, ""},
		{"too large", &Doodle{V: 1, Strokes: validDoodle(t).Strokes}, `{"doodle":{"v":1,"layer":0,"strokes":[]},"pad":"` + strings.Repeat("x", DoodleMaxMeta) + `"}`},
		{"ref with strokes", &Doodle{V: 1, Layer: 0, Ref: &DoodleRef{ID: "t", Name: "d.fogd", Size: 10}, Strokes: validDoodle(t).Strokes}, ""},
		{"ref without id", &Doodle{V: 1, Layer: 0, Ref: &DoodleRef{Name: "d.fogd", Size: 10}}, ""},
		{"no strokes no ref", &Doodle{V: 1, Layer: 0}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			meta := c.meta
			if meta == "" {
				meta = doodleMeta(t, c.d)
			}
			if _, ok, err := ParseDoodleMetadata(meta); err == nil || ok || !errors.Is(err, ErrDoodle) {
				t.Fatalf("accepted %s: ok=%v err=%v", c.name, ok, err)
			}
		})
	}
}

func TestDoodleOrderIsDeterministic(t *testing.T) {
	ids := []string{strings.Repeat("0b", 16), strings.Repeat("0a", 16), strings.Repeat("0c", 16), strings.Repeat("0d", 16)}
	layers := []DoodleLayer{
		{ID: ids[3], Doodle: &Doodle{V: 1, Base: strings.Repeat("a1", 16), Layer: 2}},
		{ID: ids[0], Doodle: &Doodle{V: 1, Layer: 0}},
		{ID: ids[2], Doodle: &Doodle{V: 1, Base: strings.Repeat("a1", 16), Layer: 1}},
		{ID: ids[1], Doodle: &Doodle{V: 1, Base: strings.Repeat("a1", 16), Layer: 2}},
	}
	want := []string{ids[0], ids[2], ids[1], ids[3]}
	first := OrderDoodleLayers(append([]DoodleLayer(nil), layers...))
	second := OrderDoodleLayers([]DoodleLayer{layers[2], layers[3], layers[1], layers[0]})
	for _, got := range [][]DoodleLayer{first, second} {
		if len(got) != len(want) {
			t.Fatalf("got %d layers", len(got))
		}
		for i, id := range want {
			if got[i].ID != id {
				t.Fatalf("order %v: got %v at %d", got, got[i].ID, i)
			}
		}
	}
}

func FuzzDoodlePoints(f *testing.F) {
	f.Add(EncodeDoodlePoints(doodlePoints(4)))
	f.Add("ABAAgAICMAAA")
	f.Fuzz(func(t *testing.T, s string) {
		pts, err := DecodeDoodlePoints(s)
		if err != nil {
			return
		}
		if len(pts) == 0 {
			return
		}
		for _, p := range pts {
			if p.X < 0 || p.X >= DoodleGridW || p.Y < 0 || p.Y >= DoodleGridH || p.Pressure < 0 || p.Pressure > 255 {
				t.Fatalf("decoder accepted an impossible point %+v", p)
			}
		}
		if again := EncodeDoodlePoints(pts); again == "" {
			t.Fatalf("re-encoded a decoded string as empty")
		}
	})
}
