package x3dh

import (
	"bytes"
	"testing"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// What the AEAD authenticates is part of the wire format: without the reserved field it is the bytes
// it always was, and with it the version, the length and the field follow.
func TestHeaderADBytes(t *testing.T) {
	x := &X3DHSession{AD: []byte("session ad")}
	h := types.RatchetHeader{DH: types.RatchetPublicKey{1, 2, 3}, PN: 0x01020304, N: 0x0a0b0c0d}
	plain := append([]byte("session ad"), h.DH[:]...)
	plain = append(plain, 1, 2, 3, 4, 0x0a, 0x0b, 0x0c, 0x0d)
	if got := x.headerAD(h); !bytes.Equal(got, plain) {
		t.Fatalf("without the field: %x, want %x", got, plain)
	}

	for name, c := range map[string]struct {
		version uint32
		pq      string
		tail    []byte
	}{
		"both":         {9, "ab", []byte{0, 0, 0, 9, 0, 0, 0, 2, 'a', 'b'}},
		"version only": {9, "", []byte{0, 0, 0, 9, 0, 0, 0, 0}},
		"bytes only":   {0, "ab", []byte{0, 0, 0, 0, 0, 0, 0, 2, 'a', 'b'}},
	} {
		with := h
		with.PQVersion, with.PQ = c.version, c.pq
		if got, want := x.headerAD(with), append(bytes.Clone(plain), c.tail...); !bytes.Equal(got, want) {
			t.Errorf("%s: %x, want %x", name, got, want)
		}
	}
}
