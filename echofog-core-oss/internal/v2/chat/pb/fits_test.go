package chatpb

import (
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Fits agrees with PadPersonal about every length near the ends of the buckets and near the lengths
// no pad can fill.
func TestFitsAgreesWithPadPersonal(t *testing.T) {
	last := Buckets[len(Buckets)-1]
	var lengths []int
	for _, size := range Buckets {
		for _, back := range []int{0, 130, 16387} {
			for d := -4; d <= 4; d++ {
				lengths = append(lengths, size-back+d)
			}
		}
	}
	refused := 0
	for _, n := range lengths {
		if n < 200 || n > last+4 {
			continue
		}
		// a message whose metadata brings its serialised form to n bytes
		m := &PersonalMessageProto{Metadata: strings.Repeat("a", n)}
		raw, err := objects.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		m.Metadata = m.Metadata[:len(m.Metadata)-(len(raw)-n)]
		if raw, err = objects.Marshal(m); err != nil || len(raw) != n {
			continue // no metadata gives this length
		}
		_, err = PadPersonal(m)
		if Fits(n) != (err == nil) {
			t.Errorf("%d bytes: Fits %v, PadPersonal %v", n, Fits(n), err)
		}
		if err != nil {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("no length was refused: the test looks in the wrong places")
	}
}
