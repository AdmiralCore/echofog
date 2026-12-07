package convlog

import (
	"encoding/hex"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// The parts of a Want go by authors: the lanes of one are named together, inside the range of their part, and a part
// stays under 16 KiB even for an author with every lane full of gaps.
func TestWantPartsKeepTheLanesOfAnAuthorTogether(t *testing.T) {
	var c Conv
	meta, tips := newMeta(c), map[string]*authorTips{}
	writers := 0
	for i := range 40 {
		var a types.PeerID
		a[0], a[1] = byte(i*6), byte(i)
		for lane := range 12 {
			var l []byte
			if lane > 0 {
				l = []byte{byte(lane)}
			}
			meta.VV[writerName(a, l)] = 5
			writers++
		}
	}
	var full types.PeerID
	full[0] = 0xff
	for lane := 1; lane <= maxLane; lane++ {
		w := writerName(full, []byte{byte(lane)})
		meta.VV[w], tips[w] = 5, &authorTips{gaps: make([]chainHash, maxMissing)}
		writers++
	}
	parts := wantParts(c, meta, tips, nil, authorRange{})
	seen, in := 0, map[string]int{}
	for i, p := range parts {
		w := p.GetWant()
		r := authorRange{w.From, w.To}
		if n := proto.Size(p); n > 16<<10 {
			t.Errorf("part %d takes %d bytes", i, n)
		}
		for _, h := range w.Have {
			name := hex.EncodeToString(h.Author) + hex.EncodeToString(h.Lane)
			if !r.hasHex(name) {
				t.Errorf("part %d names a writer outside its range", i)
			}
			if at, ok := in[string(h.Author)]; ok && at != i {
				t.Errorf("an author is cut between parts %d and %d", at, i)
			}
			in[string(h.Author)] = i
			seen++
		}
	}
	if len(parts) < 2 || seen != writers {
		t.Errorf("%d parts name %d of %d writers", len(parts), seen, writers)
	}
}
