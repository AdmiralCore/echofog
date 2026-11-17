package shape

import (
	"math"
	mrand "math/rand/v2"
	"sort"
	"testing"
)

// SURV-6b: the record sizes of the TCP carriers follow a browser's first records.

func tcpWire(plain int) int { return plain + 17 }

// ksOf is the two-sample Kolmogorov–Smirnov distance.
func ksOf(a, b []float64) float64 {
	sort.Float64s(a)
	sort.Float64s(b)
	var i, j int
	var d float64
	for i < len(a) && j < len(b) {
		x := math.Min(a[i], b[j])
		for i < len(a) && a[i] <= x {
			i++
		}
		for j < len(b) && b[j] <= x {
			j++
		}
		d = math.Max(d, math.Abs(float64(i)/float64(len(a))-float64(j)/float64(len(b))))
	}
	return d
}

func TestDefaultTLSCarriesBrowserRecordTables(t *testing.T) {
	p, err := Builtin(IDDefaultTLS)
	if err != nil {
		t.Fatal(err)
	}
	if p.Records == nil {
		t.Fatal("default-tls has no record tables")
	}
	for name, tab := range map[string][]uint16{"up": p.Records.Up, "down": p.Records.Down} {
		if len(tab) != 64 {
			t.Fatalf("%s: %d quantiles, want 64", name, len(tab))
		}
		if !sort.SliceIsSorted(tab, func(i, j int) bool { return tab[i] < tab[j] }) {
			t.Fatalf("%s table is not sorted", name)
		}
		if tab[0] < 18 || tab[len(tab)-1] > 16384+17 {
			t.Fatalf("%s: lengths %d..%d are not TLS record lengths", name, tab[0], tab[len(tab)-1])
		}
	}
	if u, err := Builtin(IDDefaultUDP); err != nil || u.Records != nil {
		t.Fatalf("default-udp must not have record tables: %v", err)
	}
}

func shaperFor(t *testing.T, client bool, seed uint64) *RecordShaper {
	t.Helper()
	p, err := Builtin(IDDefaultTLS)
	if err != nil {
		t.Fatal(err)
	}
	s := NewRecordShaper(p, client, tcpWire, mrand.New(mrand.NewPCG(seed, 1)))
	if s == nil {
		t.Fatal("no shaper for default-tls")
	}
	return s
}

func TestPlanKeepsEveryByteAndPadsOnlyTheTail(t *testing.T) {
	s := shaperFor(t, false, 1)
	r := mrand.New(mrand.NewPCG(9, 9))
	for i := 0; i < 300; i++ {
		n := 1 + r.IntN(3000)
		pieces := s.Plan(n)
		if pieces == nil {
			break // the window is over
		}
		sum := 0
		for k, pc := range pieces {
			sum += pc.Data
			if pc.Pad != 0 && k != len(pieces)-1 {
				t.Fatalf("padding inside the write: %+v", pieces)
			}
			if pc.Pad != 0 && pc.Pad < 3 {
				t.Fatalf("a padding frame of %d bytes", pc.Pad)
			}
			if pc.Data+pc.Pad > 16384 {
				t.Fatalf("a record of %d bytes", pc.Data+pc.Pad)
			}
		}
		if sum != n {
			t.Fatalf("the pieces carry %d of %d bytes", sum, n)
		}
	}
}

// What the border sees: the lengths of the records follow the table of the direction.
func TestPlanSizesFollowTheTable(t *testing.T) {
	for _, client := range []bool{true, false} {
		p, _ := Builtin(IDDefaultTLS)
		if p.Records == nil {
			t.Fatal("default-tls has no record tables")
		}
		tab := p.Records.Down
		if client {
			tab = p.Records.Up
		}
		var ref []float64
		for _, v := range tab {
			ref = append(ref, float64(v))
		}
		var got []float64
		for seed := uint64(0); seed < 400; seed++ {
			s := shaperFor(t, client, seed)
			for _, n := range []int{9000} { // a write with data enough for every draw
				for _, pc := range s.Plan(n) {
					got = append(got, float64(tcpWire(pc.Data+pc.Pad)))
				}
			}
		}
		if len(got) < 3000 {
			t.Fatalf("only %d records", len(got))
		}
		if d := ksOf(got, ref); d > 0.12 {
			t.Fatalf("client=%v: the records are %.3f away from the browser table, want at most 0.12", client, d)
		}
	}
}

// A small write is topped up a little, never to the long records of the table: those follow the data.
func TestPlanDoesNotPadToTheLongRecords(t *testing.T) {
	for seed := uint64(0); seed < 300; seed++ {
		s := shaperFor(t, false, seed)
		for _, pc := range s.Plan(60) {
			if pc.Pad > maxRecordPad {
				t.Fatalf("a padding of %d bytes", pc.Pad)
			}
		}
	}
}

func TestPlanEndsWithTheWindow(t *testing.T) {
	s := shaperFor(t, true, 5)
	total := 0
	for i := 0; i < 2000 && total < RecordWindow+4096; i++ {
		pieces := s.Plan(200)
		if pieces == nil {
			if total < RecordWindow {
				t.Fatalf("the window ended after %d bytes, want %d", total, RecordWindow)
			}
			return
		}
		for _, pc := range pieces {
			total += pc.Data + pc.Pad
		}
	}
	t.Fatal("the window never ended")
}

// ws2: a record is the outer TLS record of a WebSocket message of the inner record; a draw is turned back into
// the plaintext, and the record the border sees is as close to the draw as the framing allows.
func TestPlanCountsTheFramingOfWS2(t *testing.T) {
	ws := func(plain int) int {
		payload := plain + 22 // inner TLS record: header 5 + type 1 + tag 16
		hdr := 2
		if payload >= 126 {
			hdr = 4
		}
		return payload + hdr + 4 + 17 // client mask, outer TLS record
	}
	p, _ := Builtin(IDDefaultTLS)
	if p.Records == nil {
		t.Fatal("default-tls has no record tables")
	}
	s := NewRecordShaper(p, true, ws, mrand.New(mrand.NewPCG(3, 3)))
	if s == nil {
		t.Fatal("no shaper")
	}
	tab := map[int]bool{}
	for _, v := range p.Records.Up {
		tab[int(v)] = true
	}
	hit := 0
	n := 0
	for i := 0; i < 200; i++ {
		for _, pc := range s.Plan(5) {
			if ws(pc.Data+pc.Pad) < 60 { // under the framing's own floor (46 bytes on the client) a draw cannot be met
				continue
			}
			n++
			if tab[ws(pc.Data+pc.Pad)] {
				hit++
			}
		}
	}
	if n == 0 || float64(hit)/float64(n) < 0.85 {
		t.Fatalf("%d of %d records have a length from the table", hit, n)
	}
}

// Small writes (a chat, an idle page): the long records of the table are out of reach (the padding is capped), so the
// downward distance is larger than for a bulk write; it must stay under what the gate's classes allow (their
// smallest threshold in LAB-FIX-2b is 0.196 for idle, 0.244 for chat).
func TestPlanOfSmallWritesStaysInsideTheClassThresholds(t *testing.T) {
	p, _ := Builtin(IDDefaultTLS)
	for _, tc := range []struct {
		client bool
		tab    []uint16
		bound  float64
	}{{true, p.Records.Up, 0.05}, {false, p.Records.Down, 0.25}} {
		var ref, got []float64
		for _, v := range tc.tab {
			ref = append(ref, float64(v))
		}
		for seed := uint64(0); seed < 600; seed++ {
			s := shaperFor(t, tc.client, seed)
			for _, n := range []int{20, 120, 400, 1200} {
				for _, pc := range s.Plan(n) {
					got = append(got, float64(tcpWire(pc.Data+pc.Pad)))
				}
			}
		}
		if d := ksOf(got, ref); d > tc.bound {
			t.Fatalf("client=%v: small writes are %.3f away from the table, want at most %.2f", tc.client, d, tc.bound)
		}
	}
}
