package frame

import (
	"errors"
	"slices"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

func TestWalkFields(t *testing.T) {
	var msg []byte
	msg = protowire.AppendTag(msg, 1, protowire.VarintType)
	msg = protowire.AppendVarint(msg, 7)
	msg = protowire.AppendTag(msg, 2, protowire.BytesType)
	msg = protowire.AppendString(msg, "ab")
	msg = protowire.AppendTag(msg, 3, protowire.Fixed32Type)
	msg = protowire.AppendFixed32(msg, 8)
	msg = protowire.AppendTag(msg, 4, protowire.Fixed64Type)
	msg = protowire.AppendFixed64(msg, 9)

	errBad := errors.New("bad")
	var said string
	bad := func(what string) error { said = what; return errBad }
	var got []uint64
	var str string
	err := WalkFields(msg, bad, func(num protowire.Number, _ protowire.Type, v uint64, s []byte) error {
		got = append(got, uint64(num), v)
		str += string(s)
		return nil
	})
	if err != nil || str != "ab" || !slices.Equal(got, []uint64{1, 7, 2, 0, 3, 8, 4, 9}) {
		t.Fatalf("fields %v %q, err %v", got, str, err)
	}

	stop := errors.New("stop")
	if err := WalkFields(msg, bad, func(protowire.Number, protowire.Type, uint64, []byte) error { return stop }); !errors.Is(err, stop) {
		t.Fatalf("error of fn: %v", err)
	}

	nothing := func(protowire.Number, protowire.Type, uint64, []byte) error { return nil }
	for what, wire := range map[string][]byte{
		"protobuf tag":       {0x00},
		"protobuf wire type": protowire.AppendTag(nil, 1, protowire.StartGroupType),
		"protobuf value":     protowire.AppendTag(nil, 1, protowire.BytesType),
	} {
		said = ""
		if err := WalkFields(wire, bad, nothing); !errors.Is(err, errBad) || said != what {
			t.Errorf("%s: err %v, said %q", what, err, said)
		}
	}
}
