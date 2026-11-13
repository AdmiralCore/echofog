package chatpb

import (
	"encoding/json"
	"testing"
)

func TestToneNamesAreTheNineCodes(t *testing.T) {
	want := []string{"whisper", "shout", "cry", "sad", "scared", "joy", "sarcasm", "love", "mystic"}
	if got := ToneNames(); len(got) != len(want) {
		t.Fatalf("ToneNames() = %v, want %v", got, want)
	} else {
		seen := map[string]bool{}
		for _, n := range got {
			seen[n] = true
		}
		for _, n := range want {
			if !seen[n] {
				t.Fatalf("ToneNames() misses %q: %v", n, got)
			}
			if !IsTone(n) {
				t.Fatalf("IsTone(%q) = false", n)
			}
		}
	}
	for _, bad := range []string{"", "Shout", "shouting", "opera", "sarcasm "} {
		if IsTone(bad) {
			t.Fatalf("IsTone(%q) = true", bad)
		}
	}
}

func TestToneOfReadsEveryCode(t *testing.T) {
	for _, name := range ToneNames() {
		for _, meta := range []string{
			`{"tone":"` + name + `"}`,
			`{"tone" : "` + name + `" }`,
			"{\n \"tone\": \"" + name + "\"\n}",
		} {
			got, ok := ToneOf(meta)
			if !ok || got != name {
				t.Fatalf("ToneOf(%q) = %q, %v", meta, got, ok)
			}
		}
	}
}

func TestToneOfFallsBackToPlainText(t *testing.T) {
	cases := []string{
		"", "   ", "not json", "null", "[]", `"shout"`, "42",
		`{}`, `{"tone":null}`, `{"tone":1}`, `{"tone":true}`, `{"tone":["shout"]}`, `{"tone":{"name":"shout"}}`,
		`{"tone":""}`, `{"tone":"Shout"}`, `{"tone":"opera"}`, `{"tone":"sarcasm "}`, `{"tone":"sarcasm\n"}`,
	}
	for _, meta := range cases {
		if got, ok := ToneOf(meta); ok {
			t.Fatalf("ToneOf(%q) = %q, true; want no tone", meta, got)
		}
	}
}

// A tone shares the metadata object with a drawing: neither parser disturbs the other, and either
// may come first.
func TestToneSharesMetadataWithDoodle(t *testing.T) {
	d := &Doodle{V: 1, Strokes: []DoodleStroke{{T: 0, W: 6, C: 2,
		P: EncodeDoodlePoints([]DoodlePoint{{T: 0, X: 8, Y: 0, Pressure: 128}})}}}
	raw, err := json.Marshal(struct {
		Doodle *Doodle `json:"doodle"`
		Tone   string  `json:"tone"`
	}{d, "joy"})
	if err != nil {
		t.Fatal(err)
	}
	meta := string(raw)
	if tone, ok := ToneOf(meta); !ok || tone != "joy" {
		t.Fatalf("ToneOf(%q) = %q, %v", meta, tone, ok)
	}
	parsed, ok, err := ParseDoodleMetadata(meta)
	if err != nil || !ok || parsed == nil || parsed.Layer != 0 {
		t.Fatalf("ParseDoodleMetadata(%q) = %v, %v, %v", meta, parsed, ok, err)
	}
	// the other order of the members is the same object
	if tone, ok := ToneOf(`{"tone":"joy","doodle":` + mustJSON(t, d) + `}`); !ok || tone != "joy" {
		t.Fatalf("ToneOf with doodle first = %q, %v", tone, ok)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
