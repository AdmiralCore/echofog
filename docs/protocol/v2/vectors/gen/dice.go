package main

// Vectors of the fair dice and coin of a call (dice.json): commitments, the manifest, the result seed R, the numbers
// rolled for the seven sides, a manifest of 16 participants, the retry of the rejection loop, expand, and a negative set.
// Written from dice.md section 3, not from the Go code: the implementation's test (internal/v2/call/dice,
// vectors_test.go) checks these bytes. Added alongside the other files; nothing that exists changes.

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"sort"
)

var diceSeeds = &seedLog{}

func diceSeed(name string) []byte { return diceSeeds.get("dice " + name) }

func dstr(s string) []byte {
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(s))), s...)
}

func dsha(parts ...[]byte) [32]byte {
	var all []byte
	for _, p := range parts {
		all = append(all, p...)
	}
	return sha256.Sum256(all)
}

type dctx struct{ g, r, c string }

func (c dctx) b() []byte { return append(append(dstr(c.g), dstr(c.r)...), dstr(c.c)...) }

func dcommit(c dctx, opener, roll []byte, n int, id, s []byte) [32]byte {
	return dsha([]byte("echofog/dice/commit/2"), c.b(), opener, roll, []byte{byte(n)}, id, s)
}

type dmember struct{ id, h []byte }

func dmanifest(c dctx, opener, roll []byte, n int, ms []dmember) [32]byte {
	b := [][]byte{[]byte("echofog/dice/manifest/2"), c.b(), opener, roll, {byte(n), byte(len(ms))}}
	for _, m := range ms {
		b = append(b, m.id, m.h)
	}
	return dsha(b...)
}

func dresult(manifest [32]byte, secrets [][]byte) [32]byte {
	b := [][]byte{[]byte("echofog/dice/result/2"), manifest[:]}
	b = append(b, secrets...)
	return dsha(b...)
}

// dlim is (2^64 div n) * n.
func dlim(n uint64) *big.Int {
	two64 := new(big.Int).Lsh(big.NewInt(1), 64)
	q := new(big.Int).Div(two64, new(big.Int).SetUint64(n))
	return q.Mul(q, new(big.Int).SetUint64(n))
}

// duniform is uniform(R, N) of section 3.3 with the counter that was reached.
func duniform(seed [32]byte, n uint64) (uint64, uint32) {
	lim := dlim(n)
	for ctr := uint32(0); ; ctr++ {
		h := dsha([]byte("echofog/dice/value/2"), seed[:], binary.BigEndian.AppendUint32(nil, ctr))
		x := binary.BigEndian.Uint64(h[:8])
		if new(big.Int).SetUint64(x).Cmp(lim) < 0 {
			return x % n, ctr
		}
	}
}

// duniformDraws is the same loop over given draws, one for each counter.
func duniformDraws(n uint64, draws []uint64) (uint64, int) {
	lim := dlim(n)
	for k, x := range draws {
		if new(big.Int).SetUint64(x).Cmp(lim) < 0 {
			return x % n, k
		}
	}
	panic("dice vectors: the draws never fit")
}

func dnode(name string) []byte { return diceSeed("node " + name) }

func sortMembers(ms []dmember) {
	sort.Slice(ms, func(i, k int) bool { return string(ms[i].id) < string(ms[k].id) })
}

func hexList(bs [][]byte) []string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = hx(b)
	}
	return out
}

// diceRoll builds one whole roll of count participants and returns its description.
func diceRoll(c dctx, name string, count, n int) (O, [32]byte, [32]byte) {
	opener := dnode(name + " 0")
	roll := diceSeed("roll id " + name)[:16]
	ms := make([]dmember, count)
	secrets := map[string][]byte{}
	for k := 0; k < count; k++ {
		id := dnode(name + " " + string(rune('0'+k/10)) + string(rune('0'+k%10)))
		if k == 0 {
			id = opener
		}
		s := diceSeed("secret " + name + " " + string(rune('0'+k/10)) + string(rune('0'+k%10)))
		h := dcommit(c, opener, roll, n, id, s)
		ms[k] = dmember{id, h[:]}
		secrets[string(id)] = s
	}
	sortMembers(ms)
	var sorted [][]byte
	var parts []O
	for _, m := range ms {
		sorted = append(sorted, secrets[string(m.id)])
		parts = append(parts, O{{"id", hx(m.id)}, {"secret", hx(secrets[string(m.id)])}, {"commitment", hx(m.h)}})
	}
	m := dmanifest(c, opener, roll, n, ms)
	r := dresult(m, sorted)
	v, ctr := duniform(r, uint64(n))
	_ = ctr
	return O{
		{"sides", n}, {"opener", hx(opener)}, {"roll_id", hx(roll)},
		{"participants_sorted", parts},
		{"manifest", hx(m[:])}, {"seed_R", hx(r[:])},
		{"counter_reached", ctr}, {"uniform", v}, {"value", v + 1},
	}, m, r
}

func genDice() any {
	c := dctx{g: "grp-vectors", r: "room-1", c: "d1." + hex.EncodeToString(diceSeed("call")[:32])}

	// one roll for each of the seven sides, three participants
	var perSide []O
	var seedOfD20 [32]byte
	for _, n := range []int{2, 4, 6, 8, 10, 12, 20} {
		o, _, r := diceRoll(c, "side "+string(rune('a'+n%26)), 3, n)
		perSide = append(perSide, o)
		if n == 20 {
			seedOfD20 = r
		}
	}
	// the same seed read for every N: the rule of section 3.3 on its own
	var uniforms []O
	for _, n := range []int{2, 4, 6, 8, 10, 12, 20} {
		v, ctr := duniform(seedOfD20, uint64(n))
		uniforms = append(uniforms, O{{"n", n}, {"uniform", v}, {"counter_reached", ctr}, {"value", v + 1}})
	}
	// a manifest of 16 participants
	sixteen, _, _ := diceRoll(c, "sixteen", 16, 20)

	// the retry. A seed with x >= lim at counter 0 does not exist in reach: for N = 6 the chance is 2^-62 and for N = 20
	// it is 2^-60, so the loop is fixed here on given 64-bit draws, one for each counter; a node's test runs the same
	// loop through its draw hook, and the hash path is covered by the cases above, which all stop at counter 0.
	max := ^uint64(0)
	var retries []O
	for _, n := range []uint64{6, 20} {
		lim := dlim(n)
		limU := lim.Uint64() // (2^64 div n)*n fits in 64 bits for n that does not divide 2^64
		first, second := max, uint64(7)
		check(limU <= max && first >= limU, "the first draw is rejected")
		v, k := duniformDraws(n, []uint64{first, second})
		check(k == 1, "the retry is taken")
		retries = append(retries, O{{"n", n}, {"lim", limU}, {"draws", []uint64{first, second}}, {"accepted_counter", k}, {"uniform", v}})
	}
	// the edge: a draw just below lim is accepted at once, one at lim is not
	var edges []O
	for _, n := range []uint64{6, 20} {
		limU := dlim(n).Uint64()
		vBelow, kb := duniformDraws(n, []uint64{limU - 1, 0})
		vAt, ka := duniformDraws(n, []uint64{limU, 3})
		edges = append(edges, O{{"n", n}, {"lim", limU},
			{"draw_below_lim", limU - 1}, {"uniform", vBelow}, {"counter", kb},
			{"draw_at_lim", limU}, {"then", 3}, {"uniform_after_retry", vAt}, {"counter_after_retry", ka}})
	}

	exp := func(label string, k uint32) O {
		h := dsha([]byte("echofog/dice/expand/2"), seedOfD20[:], []byte{byte(len(label))}, []byte(label), binary.BigEndian.AppendUint32(nil, k))
		return O{{"label", label}, {"k", k}, {"expand", hx(h[:])}}
	}
	expands := []O{exp("test", 0), exp("test", 1), exp("", 0), exp("deal", 7)}

	// the negative set, over a roll of three
	nopener := dnode("neg 0")
	nroll := diceSeed("roll id neg")[:16]
	nid := dnode("neg 1")
	ns := diceSeed("secret neg 1")
	nh := dcommit(c, nopener, nroll, 6, nid, ns)
	other := diceSeed("secret neg other")
	otherH := dcommit(c, nopener, nroll, 6, nid, other)
	check(nh != otherH, "secrets differ")
	commitCases := []O{
		{{"name", "commitment of the secret that was committed"}, {"group", c.g}, {"room", c.r}, {"call", c.c}, {"opener", hx(nopener)}, {"roll_id", hx(nroll)}, {"sides", 6}, {"id", hx(nid)}, {"secret", hx(ns)}, {"commitment", hx(nh[:])}, {"opens", true}},
		{{"name", "a reveal that does not open its commitment"}, {"group", c.g}, {"room", c.r}, {"call", c.c}, {"opener", hx(nopener)}, {"roll_id", hx(nroll)}, {"sides", 6}, {"id", hx(nid)}, {"secret", hx(other)}, {"commitment", hx(nh[:])}, {"opens", false}},
	}
	for _, v := range []struct {
		name string
		c    dctx
		n    int
	}{
		{"a commit of another group", dctx{"grp-other", c.r, c.c}, 6},
		{"a commit of another room", dctx{c.g, "room-2", c.c}, 6},
		{"a commit of another call", dctx{c.g, c.r, "d1." + hex.EncodeToString(diceSeed("call other")[:32])}, 6},
		{"a commit of another number of sides", c, 20},
	} {
		h := dcommit(v.c, nopener, nroll, v.n, nid, ns)
		check(h != nh, "another context gives another commitment")
		commitCases = append(commitCases, O{{"name", v.name}, {"group", c.g}, {"room", c.r}, {"call", c.c}, {"opener", hx(nopener)}, {"roll_id", hx(nroll)}, {"sides", 6}, {"id", hx(nid)}, {"secret", hx(ns)},
			{"commitment", hx(h[:])}, {"opens", false}})
	}
	// a manifest with a different commitment is a different manifest
	a := dmember{dnode("neg a"), nh[:]}
	b := dmember{dnode("neg b"), otherH[:]}
	ms := []dmember{a, b}
	sortMembers(ms)
	m1 := dmanifest(c, nopener, nroll, 6, ms)
	ms2 := []dmember{ms[0], {ms[1].id, nh[:]}}
	m2 := dmanifest(c, nopener, nroll, 6, ms2)
	check(m1 != m2, "a different commitment gives a different manifest")
	manifests := O{{"members", []O{{{"id", hx(ms[0].id)}, {"commitment", hx(ms[0].h)}}, {{"id", hx(ms[1].id)}, {"commitment", hx(ms[1].h)}}}},
		{"manifest", hx(m1[:])},
		{"same_ids_other_commitment_of_the_second", O{{"commitment", hx(nh[:])}, {"manifest", hx(m2[:])}}}}

	// wire cases of close: p is the list of the first 16 bytes of the node IDs, strictly ascending, at least 2 and at most 16
	p1, p2, p3 := dnode("close 1")[:16], dnode("close 2")[:16], dnode("close 3")[:16]
	ps := [][]byte{p1, p2, p3}
	sort.Slice(ps, func(i, k int) bool { return string(ps[i]) < string(ps[k]) })
	closeWire := func(list ...[]byte) string {
		s := `{"ph":"close","i":"` + hx(nroll) + `","p":[`
		for k, p := range list {
			if k > 0 {
				s += ","
			}
			s += `"` + hx(p) + `"`
		}
		return s + `]}`
	}
	wire := []O{
		{{"name", "a close with the list sorted"}, {"event", closeWire(ps...)}, {"accepted", true}},
		{{"name", "a close with an unsorted list"}, {"event", closeWire(ps[1], ps[0], ps[2])}, {"accepted", false}},
		{{"name", "a close with a participant twice"}, {"event", closeWire(ps[0], ps[0], ps[1])}, {"accepted", false}},
		{{"name", "a close with a list of one"}, {"event", closeWire(ps[0])}, {"accepted", false}},
		{{"name", "a close with an empty list"}, {"event", closeWire()}, {"accepted", false}},
	}
	// a close of seventeen is refused: the limit is 16
	var many [][]byte
	for k := 0; k < 17; k++ {
		many = append(many, dnode("many "+string(rune('a'+k)))[:16])
	}
	sort.Slice(many, func(i, k int) bool { return string(many[i]) < string(many[k]) })
	wire = append(wire, O{{"name", "a close with seventeen participants"}, {"event", closeWire(many...)}, {"accepted", false}})
	wire = append(wire, O{{"name", "a close with sixteen participants"}, {"event", closeWire(many[:16]...)}, {"accepted", true}})

	return O{
		{"description", "fair dice and coin of a call, dice.md section 3: the commitment, the manifest, the result seed, the number rolled, expand, and the negative set"},
		{"seeds", diceSeeds.o},
		{"context", O{{"group", c.g}, {"room", c.r}, {"call", c.c}}},
		{"layout", "commit = SHA-256(\"echofog/dice/commit/2\" ‖ str(g) ‖ str(r) ‖ str(c) ‖ O ‖ I ‖ u8(N) ‖ id ‖ s); manifest = SHA-256(\"echofog/dice/manifest/2\" ‖ str(g) ‖ str(r) ‖ str(c) ‖ O ‖ I ‖ u8(N) ‖ u8(count) ‖ (id ‖ h)...) with the members ascending by node ID; R = SHA-256(\"echofog/dice/result/2\" ‖ M ‖ s...) in the same order; x = first 8 bytes of SHA-256(\"echofog/dice/value/2\" ‖ R ‖ u32(ctr)) big-endian; value = 1 + x mod N when x < (2^64 div N) * N"},
		{"rolls", perSide},
		{"one_seed_for_every_n", O{{"seed_R", hx(seedOfD20[:])}, {"values", uniforms}}},
		{"sixteen_participants", sixteen},
		{"retry", O{{"note", "no hash reaches x >= lim in practice (the chance is below 2^-59), so the retry is fixed on given draws, one for each counter"}, {"cases", retries}, {"edges", edges}}},
		{"expand", expands},
		{"negative", O{{"commitments", commitCases}, {"manifest", manifests}, {"close_wire", wire}}},
	}
}
