package stage

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The bytes of a roster and of its hash are a vector: docs/protocol/v2/vectors/stage.json, with a copy in testdata (stage.md §13).
const (
	vectorSpec = "../../../../../docs/protocol/v2/vectors/stage.json"
	vectorCopy = "testdata/stage.json"
)

type vectorCase struct {
	Name  string   `json:"name"`
	N     uint32   `json:"n"`
	M     uint8    `json:"m"`
	Sp    []string `json:"sp"`
	E     string   `json:"e"`
	Canon string   `json:"canonical_hex"`
	Hash  string   `json:"hash"`
}

func vectorCases() []vectorCase {
	var out []vectorCase
	for _, c := range []struct {
		name string
		r    Roster
	}{
		{"empty open", Roster{N: 1, M: 0}},
		{"stage, no speaker", Roster{N: 2, M: 1}},
		{"two speakers, unsorted", Roster{N: 5, M: 1, Sp: []string{peer(2), peer(1)}}},
		{"sixteen speakers at the top epoch", Roster{N: MaxEpoch, M: 1, Sp: peers(1, 17)}},
	} {
		sp := c.r.Sp
		if sp == nil {
			sp = []string{}
		}
		out = append(out, vectorCase{Name: c.name, N: c.r.N, M: c.r.M, Sp: sp, E: string(EncodeStage(c.r)),
			Canon: hexOf(c.r.canonical()), Hash: c.r.Hash()})
	}
	return out
}

func hexOf(b []byte) string {
	const d = "0123456789abcdef"
	var sb strings.Builder
	for _, c := range b {
		sb.WriteByte(d[c>>4])
		sb.WriteByte(d[c&15])
	}
	return sb.String()
}

func vectorBytes() []byte {
	b, _ := json.MarshalIndent(map[string]any{
		"about": "stage.md §4.3, §3.5: the canonical roster bytes (epoch u32 BE, mode, the speakers' 32-byte peers sorted) and the roster hash sr (first 8 bytes of SHA-256, base64url); e is the member of a stage message",
		"cases": vectorCases(),
	}, "", "  ")
	return append(b, '\n')
}

func TestVectorIsWhatTheCodeMakes(t *testing.T) {
	if os.Getenv("STAGE_WRITE_VECTOR") == "1" {
		for _, p := range []string{vectorSpec, vectorCopy} {
			if err := os.MkdirAll(p[:strings.LastIndex(p, "/")], 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, vectorBytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	spec, err := os.ReadFile(vectorSpec)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := os.ReadFile(vectorCopy)
	if err != nil {
		t.Fatal(err)
	}
	norm := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) } // a checkout with autocrlf
	if !bytes.Equal(norm(spec), vectorBytes()) {
		t.Fatal("the vector in docs/protocol/v2/vectors is not what the code makes")
	}
	if !bytes.Equal(norm(spec), norm(cp)) {
		t.Fatal("the copy of the vector in testdata differs from the spec's")
	}
}
