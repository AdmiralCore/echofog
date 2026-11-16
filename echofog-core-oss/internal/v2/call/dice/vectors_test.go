package dice

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The vectors are copied from docs/protocol/v2/vectors into internal/v2/testdata so the module tests stand alone;
// TestDiceVectorCopyMatchesSpec keeps the copy in sync. The generator wrote them from dice.md section 3, not from
// this package, so a disagreement is a bug in one of the two.
const testdata = "../../testdata/dice.json"

type vParticipant struct {
	ID         string `json:"id"`
	Secret     string `json:"secret"`
	Commitment string `json:"commitment"`
}

type vRoll struct {
	Sides        int            `json:"sides"`
	Opener       string         `json:"opener"`
	RollID       string         `json:"roll_id"`
	Participants []vParticipant `json:"participants_sorted"`
	Manifest     string         `json:"manifest"`
	SeedR        string         `json:"seed_R"`
	Counter      int            `json:"counter_reached"`
	Uniform      uint64         `json:"uniform"`
	Value        int            `json:"value"`
}

type vCommit struct {
	Name       string `json:"name"`
	Group      string `json:"group"`
	Room       string `json:"room"`
	Call       string `json:"call"`
	Opener     string `json:"opener"`
	RollID     string `json:"roll_id"`
	Sides      int    `json:"sides"`
	ID         string `json:"id"`
	Secret     string `json:"secret"`
	Commitment string `json:"commitment"`
	Opens      bool   `json:"opens"`
}

type vFile struct {
	Context struct{ Group, Room, Call string } `json:"context"`
	Rolls   []vRoll                             `json:"rolls"`
	OneSeed struct {
		SeedR  string `json:"seed_R"`
		Values []struct {
			N       uint64 `json:"n"`
			Uniform uint64 `json:"uniform"`
			Value   int    `json:"value"`
		} `json:"values"`
	} `json:"one_seed_for_every_n"`
	Sixteen vRoll `json:"sixteen_participants"`
	Retry   struct {
		Cases []struct {
			N       uint64   `json:"n"`
			Lim     uint64   `json:"lim"`
			Draws   []uint64 `json:"draws"`
			Counter int      `json:"accepted_counter"`
			Uniform uint64   `json:"uniform"`
		} `json:"cases"`
		Edges []struct {
			N          uint64 `json:"n"`
			Below      uint64 `json:"draw_below_lim"`
			Uniform    uint64 `json:"uniform"`
			At         uint64 `json:"draw_at_lim"`
			Then       uint64 `json:"then"`
			AfterRetry uint64 `json:"uniform_after_retry"`
		} `json:"edges"`
	} `json:"retry"`
	Expand []struct {
		Label  string `json:"label"`
		K      uint32 `json:"k"`
		Expand string `json:"expand"`
	} `json:"expand"`
	Negative struct {
		Commitments []vCommit `json:"commitments"`
		Manifest    struct {
			Members []struct {
				ID         string `json:"id"`
				Commitment string `json:"commitment"`
			} `json:"members"`
			Manifest string `json:"manifest"`
			Other    struct {
				Commitment string `json:"commitment"`
				Manifest   string `json:"manifest"`
			} `json:"same_ids_other_commitment_of_the_second"`
		} `json:"manifest"`
		Close []struct {
			Name     string `json:"name"`
			Event    string `json:"event"`
			Accepted bool   `json:"accepted"`
		} `json:"close_wire"`
	} `json:"negative"`
}

func vhex(t *testing.T, s string, n int) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != n {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

func vid(t *testing.T, s string) (id ID) { copy(id[:], vhex(t, s, 32)); return }
func v32(t *testing.T, s string) (b [32]byte) {
	copy(b[:], vhex(t, s, 32))
	return
}

func loadVectors(t *testing.T) vFile {
	t.Helper()
	raw, err := os.ReadFile(testdata)
	if err != nil {
		t.Fatal(err)
	}
	var f vFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func checkRoll(t *testing.T, ctx Ctx, r vRoll) {
	t.Helper()
	opener := vid(t, r.Opener)
	var i RollID
	copy(i[:], vhex(t, r.RollID, 16))
	var ms []Member
	var secrets [][32]byte
	for _, p := range r.Participants {
		id, s := vid(t, p.ID), v32(t, p.Secret)
		h := Commit(ctx, opener, i, r.Sides, id, s)
		if hex.EncodeToString(h[:]) != p.Commitment {
			t.Fatalf("commitment of %s: got %x, want %s", p.ID[:8], h, p.Commitment)
		}
		ms = append(ms, Member{ID: id, H: h})
		secrets = append(secrets, s)
	}
	m := Manifest(ctx, opener, i, r.Sides, ms)
	if hex.EncodeToString(m[:]) != r.Manifest {
		t.Fatalf("manifest: got %x, want %s", m, r.Manifest)
	}
	seed := Seed(m, secrets)
	if hex.EncodeToString(seed[:]) != r.SeedR {
		t.Fatalf("seed: got %x, want %s", seed, r.SeedR)
	}
	if u := Uniform(seed, uint64(r.Sides)); u != r.Uniform {
		t.Fatalf("uniform: got %d, want %d", u, r.Uniform)
	}
	if v := Value(seed, r.Sides); v != r.Value {
		t.Fatalf("value: got %d, want %d", v, r.Value)
	}
}

func TestDiceVectorsRollsAndSixteen(t *testing.T) {
	f := loadVectors(t)
	ctx := Ctx{G: f.Context.Group, R: f.Context.Room, C: f.Context.Call}
	if len(f.Rolls) != len(Sides) {
		t.Fatalf("%d rolls, want one for each of %d sides", len(f.Rolls), len(Sides))
	}
	for _, r := range f.Rolls {
		if !ValidSides(r.Sides) || len(r.Participants) != 3 {
			t.Fatalf("roll %+v", r)
		}
		checkRoll(t, ctx, r)
	}
	if len(f.Sixteen.Participants) != 16 {
		t.Fatalf("%d participants, want 16", len(f.Sixteen.Participants))
	}
	checkRoll(t, ctx, f.Sixteen)
}

func TestDiceVectorsOneSeedForEveryN(t *testing.T) {
	f := loadVectors(t)
	seed := v32(t, f.OneSeed.SeedR)
	for _, v := range f.OneSeed.Values {
		if got := Uniform(seed, v.N); got != v.Uniform {
			t.Errorf("n=%d: got %d, want %d", v.N, got, v.Uniform)
		}
		if got := Value(seed, int(v.N)); got != v.Value {
			t.Errorf("n=%d value: got %d, want %d", v.N, got, v.Value)
		}
	}
}

func TestDiceVectorsTheRetryOfTheRejectionLoop(t *testing.T) {
	f := loadVectors(t)
	draws := func(ds ...uint64) func(uint32) uint64 {
		return func(ctr uint32) uint64 { return ds[ctr] }
	}
	for _, c := range f.Retry.Cases {
		calls := 0
		got := UniformFrom(c.N, func(ctr uint32) uint64 { calls++; return draws(c.Draws...)(ctr) })
		if got != c.Uniform || calls != c.Counter+1 {
			t.Errorf("n=%d: got %d after %d draws, want %d after %d", c.N, got, calls, c.Uniform, c.Counter+1)
		}
	}
	for _, e := range f.Retry.Edges {
		if got := UniformFrom(e.N, draws(e.Below, 0)); got != e.Uniform {
			t.Errorf("n=%d below lim: got %d, want %d", e.N, got, e.Uniform)
		}
		if got := UniformFrom(e.N, draws(e.At, e.Then)); got != e.AfterRetry {
			t.Errorf("n=%d at lim: got %d, want %d", e.N, got, e.AfterRetry)
		}
	}
}

func TestDiceVectorsExpand(t *testing.T) {
	f := loadVectors(t)
	seed := v32(t, f.OneSeed.SeedR)
	for _, e := range f.Expand {
		got := Expand(seed, e.Label, e.K)
		if hex.EncodeToString(got[:]) != e.Expand {
			t.Errorf("expand(%q,%d): got %x, want %s", e.Label, e.K, got, e.Expand)
		}
	}
}

func TestDiceVectorsNegative(t *testing.T) {
	f := loadVectors(t)
	for _, c := range f.Negative.Commitments {
		ctx := Ctx{G: c.Group, R: c.Room, C: c.Call}
		var i RollID
		copy(i[:], vhex(t, c.RollID, 16))
		h := Commit(ctx, vid(t, c.Opener), i, c.Sides, vid(t, c.ID), v32(t, c.Secret))
		if opens := hex.EncodeToString(h[:]) == c.Commitment; opens != c.Opens {
			t.Errorf("%s: opens = %v, want %v", c.Name, opens, c.Opens)
		}
	}
	m := f.Negative.Manifest
	ctx := Ctx{G: f.Context.Group, R: f.Context.Room, C: f.Context.Call}
	// the opener and roll id of the negative set are the ones its commitment cases use
	c0 := f.Negative.Commitments[0]
	opener := vid(t, c0.Opener)
	var i RollID
	copy(i[:], vhex(t, c0.RollID, 16))
	build := func(second string) [32]byte {
		var ms []Member
		for k, mm := range m.Members {
			h := mm.Commitment
			if k == 1 && second != "" {
				h = second
			}
			ms = append(ms, Member{ID: vid(t, mm.ID), H: v32(t, h)})
		}
		return Manifest(ctx, opener, i, 6, ms)
	}
	if got := build(""); hex.EncodeToString(got[:]) != m.Manifest {
		t.Errorf("manifest: got %x, want %s", got, m.Manifest)
	}
	got := build(m.Other.Commitment)
	if hex.EncodeToString(got[:]) != m.Other.Manifest || m.Other.Manifest == m.Manifest {
		t.Errorf("manifest with another commitment: got %x, want %s (and not %s)", got, m.Other.Manifest, m.Manifest)
	}
	for _, c := range f.Negative.Close {
		_, err := Decode(json.RawMessage(c.Event))
		if (err == nil) != c.Accepted {
			t.Errorf("%s: accepted = %v, want %v", c.Name, err == nil, c.Accepted)
		}
	}
}

func TestDiceVectorCopyMatchesSpec(t *testing.T) {
	spec := filepath.Join("..", "..", "..", "..", "..", "docs", "protocol", "v2", "vectors", "dice.json")
	a, err := os.ReadFile(spec)
	if err != nil {
		t.Skip("spec vectors not present (OSS copy)")
	}
	b, err := os.ReadFile(testdata)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.ReplaceAll(a, []byte("\r\n"), []byte("\n")), bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))) {
		t.Error("dice.json: testdata copy differs from docs/protocol/v2/vectors")
	}
}
