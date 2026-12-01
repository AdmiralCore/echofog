package frame

import (
	"bytes"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

func TestPassGrantWire(t *testing.T) {
	g := PassGrant{Secret: bytes.Repeat([]byte{7}, PassGrantSecretLen), NotAfter: 1_900_000_000}
	raw := g.Append(nil)
	// field 1, bytes, 16; field 2, varint
	want := protowire.AppendTag(nil, 1, protowire.BytesType)
	want = protowire.AppendBytes(want, g.Secret)
	want = protowire.AppendTag(want, 2, protowire.VarintType)
	want = protowire.AppendVarint(want, g.NotAfter)
	if !bytes.Equal(raw, want) {
		t.Fatalf("encoding %x, want %x", raw, want)
	}
	if len(raw) > MaxPassGrant {
		t.Fatalf("%d bytes exceed the limit", len(raw))
	}
	got, err := ParsePassGrant(raw)
	if err != nil || !bytes.Equal(got.Secret, g.Secret) || got.NotAfter != g.NotAfter {
		t.Fatalf("parse: %+v %v", got, err)
	}
	// an unknown field of a later version is skipped
	more := protowire.AppendTag(append([]byte(nil), raw...), 9, protowire.VarintType)
	if _, err := ParsePassGrant(protowire.AppendVarint(more, 1)); err != nil {
		t.Fatalf("unknown field: %v", err)
	}
}

func TestPassGrantRefused(t *testing.T) {
	ok := PassGrant{Secret: bytes.Repeat([]byte{7}, PassGrantSecretLen), NotAfter: 5}.Append(nil)
	short := PassGrant{Secret: []byte{1, 2, 3}, NotAfter: 5}.Append(nil)
	noExpiry := protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), bytes.Repeat([]byte{7}, 16))
	long := append(append([]byte(nil), ok...), bytes.Repeat([]byte{0x48, 0x01}, 40)...)
	for name, p := range map[string][]byte{"empty": nil, "short secret": short, "no expiry": noExpiry, "over the limit": long,
		"truncated": ok[:len(ok)-1]} {
		if _, err := ParsePassGrant(p); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPassGrantRegistry(t *testing.T) {
	i, known := SessionType(TypePassGrant)
	if !known || TypePassGrant != 0x0e || i.Max != 64 || i.Where != WhereControl || i.Feature != 0x0014 {
		t.Fatalf("registry entry %+v", i)
	}
}
