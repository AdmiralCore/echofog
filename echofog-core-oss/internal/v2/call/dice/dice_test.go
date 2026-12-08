package dice

import (
	"bytes"
	"encoding/hex"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
)

func id(b byte) (x ID) {
	for i := range x {
		x[i] = b
	}
	return
}

func secret(seed uint64, k byte) (s [32]byte) {
	r := rand.New(rand.NewPCG(seed, uint64(k)))
	for i := range s {
		s[i] = byte(r.Uint32())
	}
	return
}

var testCtx = Ctx{G: "group-1", R: "room-1", C: "call-1"}

// The commitment binds the group, the room, the call, the roll, the opener, the sides, the account and the secret:
// changing any of them changes it (dice.md section 3.1), so a commitment or a reveal of one roll opens nothing in another.
func TestCommitBindsEverything(t *testing.T) {
	o, i, n, a, s := id(1), RollID{9}, 6, id(2), secret(1, 1)
	base := Commit(testCtx, o, i, n, a, s)
	same := Commit(testCtx, o, i, n, a, s)
	if base != same {
		t.Fatal("commit is not deterministic")
	}
	variants := map[string][32]byte{
		"group":  Commit(Ctx{"group-2", "room-1", "call-1"}, o, i, n, a, s),
		"room":   Commit(Ctx{"group-1", "room-2", "call-1"}, o, i, n, a, s),
		"call":   Commit(Ctx{"group-1", "room-1", "call-2"}, o, i, n, a, s),
		"opener": Commit(testCtx, id(3), i, n, a, s),
		"roll":   Commit(testCtx, o, RollID{8}, n, a, s),
		"sides":  Commit(testCtx, o, i, 20, a, s),
		"id":     Commit(testCtx, o, i, n, id(4), s),
		"secret": Commit(testCtx, o, i, n, a, secret(2, 1)),
		// the strings are length-prefixed: moving a byte between group and room is another commitment
		"shift": Commit(Ctx{"group-1r", "oom-1", "call-1"}, o, i, n, a, s),
	}
	for name, v := range variants {
		if v == base {
			t.Errorf("the commitment does not depend on the %s", name)
		}
	}
}

func TestResultDependsOnEverySecretAndTheSet(t *testing.T) {
	ms := []Member{{ID: id(1), H: [32]byte{1}}, {ID: id(2), H: [32]byte{2}}, {ID: id(3), H: [32]byte{3}}}
	SortMembers(ms)
	m := Manifest(testCtx, id(1), RollID{1}, 6, ms)
	secrets := [][32]byte{secret(1, 1), secret(1, 2), secret(1, 3)}
	r0 := Seed(m, secrets)
	for k := range secrets {
		alt := append([][32]byte(nil), secrets...)
		alt[k] = secret(2, byte(k))
		if Seed(m, alt) == r0 {
			t.Errorf("the seed does not depend on the secret of participant %d", k)
		}
	}
	ms2 := append([]Member(nil), ms...)
	ms2[1].H = [32]byte{99}
	if Manifest(testCtx, id(1), RollID{1}, 6, ms2) == m {
		t.Fatal("the manifest does not depend on a commitment")
	}
	if Manifest(testCtx, id(1), RollID{1}, 6, ms[:2]) == m {
		t.Fatal("the manifest does not depend on the set")
	}
}

func TestSortMembersIsByNodeID(t *testing.T) {
	ms := []Member{{ID: id(9)}, {ID: id(1)}, {ID: id(5)}}
	SortMembers(ms)
	if ms[0].ID != id(1) || ms[1].ID != id(5) || ms[2].ID != id(9) {
		t.Fatalf("order %v", ms)
	}
}

// chi-square of the values of a die over many seeds: a bound, not a flake (fixed generator).
func TestValueIsUniform(t *testing.T) {
	for _, n := range []int{2, 4, 6, 8, 10, 12, 20} {
		const draws = 120000
		counts := make([]int, n)
		r := rand.New(rand.NewPCG(7, uint64(n)))
		for k := 0; k < draws; k++ {
			var seed [32]byte
			for i := range seed {
				seed[i] = byte(r.Uint32())
			}
			v := Value(seed, n)
			if v < 1 || v > n {
				t.Fatalf("d%d showed %d", n, v)
			}
			counts[v-1]++
		}
		exp := float64(draws) / float64(n)
		chi := 0.0
		for _, c := range counts {
			chi += (float64(c) - exp) * (float64(c) - exp) / exp
		}
		// 0.001 critical value for n-1 degrees of freedom, by Wilson-Hilferty: loose enough never to flake
		df := float64(n - 1)
		crit := df * math.Pow(1-2/(9*df)+3.09*math.Sqrt(2/(9*df)), 3)
		if chi > crit*1.5 {
			t.Errorf("d%d: chi-square %.1f beyond %.1f", n, chi, crit)
		}
	}
}

// The rejection loop: a draw in the last, partial block is not used, the next counter is. A hash reaches it with chance
// below 2^-58, so the loop is tested with draws chosen by hand.
func TestUniformRetriesInThePartialBlock(t *testing.T) {
	const n = 6
	// 2^64 mod 6 = 4, so the rejected draws are the last four values of the range
	draws := []uint64{^uint64(0), ^uint64(0) - 3, 14, 99}
	var asked []uint32
	got := UniformFrom(n, func(ctr uint32) uint64 { asked = append(asked, ctr); return draws[ctr] })
	if got != 14%n {
		t.Fatalf("got %d, want %d", got, 14%n)
	}
	if len(asked) != 3 {
		t.Fatalf("asked counters %v, want 0, 1 and 2", asked)
	}
	// a draw just under the block is kept
	if UniformFrom(n, func(uint32) uint64 { return ^uint64(0) - 4 }) != (^uint64(0)-4)%n {
		t.Fatal("a draw inside the block was rejected")
	}
	// the sides that divide 2^64 never retry
	for _, m := range []uint64{2, 4, 8} {
		calls := 0
		UniformFrom(m, func(uint32) uint64 { calls++; return ^uint64(0) })
		if calls != 1 {
			t.Errorf("d%d retried", m)
		}
	}
	// the boundary for 20: 2^64 mod 20 = 16
	if UniformFrom(20, func(c uint32) uint64 {
		if c == 0 {
			return ^uint64(0) - 15
		}
		return 7
	}) != 7 {
		t.Fatal("d20 did not retry at the boundary")
	}
}

func TestCoinIsOneOrTwo(t *testing.T) {
	seen := map[int]bool{}
	for k := 0; k < 64; k++ {
		seen[Value(secret(3, byte(k)), 2)] = true
	}
	if len(seen) != 2 || !seen[1] || !seen[2] {
		t.Fatalf("a coin showed %v", seen)
	}
}

func TestExpandIsPublicAndSeparatedByLabelAndIndex(t *testing.T) {
	seed := secret(5, 5)
	a, b, c := Expand(seed, "order", 0), Expand(seed, "order", 1), Expand(seed, "pick", 0)
	if a == b || a == c || b == c {
		t.Fatal("expand does not separate labels and indexes")
	}
	if Expand(seed, "order", 0) != a {
		t.Fatal("expand is not deterministic")
	}
}

// ---- the wire ----------------------------------------------------------------------------------------------

func hx(n int, c byte) string { return strings.Repeat(string([]byte{c}), 2*n) }

func TestDecodeAcceptsTheFourPhases(t *testing.T) {
	good := map[string]string{
		"open":    `{"ph":"open","i":"` + hx(16, 'a') + `","n":6}`,
		"coin":    `{"ph":"open","i":"` + hx(16, 'a') + `","n":2}`,
		"commit":  `{"ph":"commit","o":"` + hx(32, 'b') + `","i":"` + hx(16, 'a') + `","h":"` + hx(32, 'c') + `"}`,
		"close":   `{"ph":"close","i":"` + hx(16, 'a') + `","p":["` + hx(16, '1') + `","` + hx(16, '2') + `"]}`,
		"reveal":  `{"ph":"reveal","o":"` + hx(32, 'b') + `","i":"` + hx(16, 'a') + `","s":"` + hx(32, 'd') + `","m":"` + hx(32, 'e') + `"}`,
		"revealE": `{"ph":"reveal","o":"` + hx(32, 'b') + `","i":"` + hx(16, 'a') + `","s":"` + hx(32, 'd') + `","m":""}`,
	}
	for name, raw := range good {
		ev, err := Decode([]byte(raw))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if string(ev.JSON()) != raw {
			t.Errorf("%s: round trip\n got %s\nwant %s", name, ev.JSON(), raw)
		}
	}
	ev, _ := Decode([]byte(good["revealE"]))
	if !ev.NM {
		t.Error("an empty m is not read as such")
	}
}

func TestDecodeRefusesWhatSection1Refuses(t *testing.T) {
	i := hx(16, 'a')
	o := hx(32, 'b')
	var ps17 []string
	for k := 0; k < 17; k++ {
		ps17 = append(ps17, `"`+hex.EncodeToString(append(bytes.Repeat([]byte{0}, 15), byte(k)))+`"`)
	}
	bad := map[string]string{
		"no phase":          `{"i":"` + i + `","n":6}`,
		"unknown phase":     `{"ph":"roll","i":"` + i + `"}`,
		"seven sides":       `{"ph":"open","i":"` + i + `","n":7}`,
		"one side":          `{"ph":"open","i":"` + i + `","n":1}`,
		"sides as string":   `{"ph":"open","i":"` + i + `","n":"6"}`,
		"upper case id":     `{"ph":"open","i":"` + strings.ToUpper(i) + `","n":6}`,
		"short id":          `{"ph":"open","i":"` + hx(15, 'a') + `","n":6}`,
		"no id":             `{"ph":"open","n":6}`,
		"commit no h":       `{"ph":"commit","o":"` + o + `","i":"` + i + `"}`,
		"commit short h":    `{"ph":"commit","o":"` + o + `","i":"` + i + `","h":"` + hx(31, 'c') + `"}`,
		"close one":         `{"ph":"close","i":"` + i + `","p":["` + hx(16, '1') + `"]}`,
		"close unsorted":    `{"ph":"close","i":"` + i + `","p":["` + hx(16, '2') + `","` + hx(16, '1') + `"]}`,
		"close duplicate":   `{"ph":"close","i":"` + i + `","p":["` + hx(16, '1') + `","` + hx(16, '1') + `"]}`,
		"close 17":          `{"ph":"close","i":"` + i + `","p":[` + strings.Join(ps17, ",") + `]}`,
		"close long prefix": `{"ph":"close","i":"` + i + `","p":["` + hx(17, '1') + `","` + hx(17, '2') + `"]}`,
		"reveal no m":       `{"ph":"reveal","o":"` + o + `","i":"` + i + `","s":"` + hx(32, 'd') + `"}`,
		"reveal bad m":      `{"ph":"reveal","o":"` + o + `","i":"` + i + `","s":"` + hx(32, 'd') + `","m":"zz"}`,
		"reveal null m":     `{"ph":"reveal","o":"` + o + `","i":"` + i + `","s":"` + hx(32, 'd') + `","m":null}`,
		"not an object":     `[1,2]`,
		"empty":             ``,
		"upper key":         `{"PH":"open","i":"` + i + `","n":6}`,
	}
	for name, raw := range bad {
		if _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("%s was accepted: %s", name, raw)
		}
	}
	// a member the phase does not have is ignored; one of another type is not
	if _, err := Decode([]byte(`{"ph":"open","i":"` + i + `","n":6,"x":1,"s":"anything"}`)); err != nil {
		t.Errorf("an extra member refused: %v", err)
	}
	if _, err := Decode([]byte(strings.Repeat(" ", 1000))); err == nil {
		t.Error("an oversized payload was read")
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte(`{"ph":"open","i":"` + hx(16, 'a') + `","n":6}`))
	f.Add([]byte(`{"ph":"close","i":"` + hx(16, 'a') + `","p":["` + hx(16, '1') + `","` + hx(16, '2') + `"]}`))
	f.Add([]byte(`{"ph":"reveal","o":"` + hx(32, 'b') + `","i":"` + hx(16, 'a') + `","s":"` + hx(32, 'd') + `","m":""}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		ev, err := Decode(raw)
		if err != nil {
			return
		}
		// what is accepted is canonical: it writes back to something that reads back the same
		again, err := Decode(ev.JSON())
		if err != nil {
			t.Fatalf("an accepted event does not read back: %v", err)
		}
		if string(again.JSON()) != string(ev.JSON()) {
			t.Fatalf("not stable: %s vs %s", again.JSON(), ev.JSON())
		}
		if ev.Ph == PhaseClose && (len(ev.P) < 2 || len(ev.P) > MaxParticipants) {
			t.Fatalf("a close with %d participants", len(ev.P))
		}
		if ev.Ph == PhaseOpen && !ValidSides(ev.N) {
			t.Fatalf("sides %d", ev.N)
		}
	})
}

// The cost of a roll of attackers (dice.md section 9.1): the share of liked outcomes of an attacker that cancels every
// roll it dislikes, with a rolls, is 1 - (1-p)^a.
func TestCancellingModelMatchesTheTable(t *testing.T) {
	const trials = 400000
	r := rand.New(rand.NewPCG(11, 22))
	for _, tc := range []struct {
		a int
		p float64
	}{{1, 0.5}, {2, 0.5}, {3, 0.5}, {5, 0.5}, {2, 0.05}, {3, 0.05}} {
		hit := 0
		for k := 0; k < trials; k++ {
			for j := 0; j < tc.a; j++ {
				if r.Float64() < tc.p {
					hit++
					break
				}
			}
		}
		got := float64(hit) / trials
		want := 1 - math.Pow(1-tc.p, float64(tc.a))
		if math.Abs(got-want) > 0.005 {
			t.Errorf("a=%d p=%v: %.4f, want %.4f", tc.a, tc.p, got, want)
		}
	}
}
