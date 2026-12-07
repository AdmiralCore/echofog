package frame

import "google.golang.org/protobuf/encoding/protowire"

// FieldFunc takes one field of a protobuf message: v for varint and fixed fields, s for
// length-delimited ones.
type FieldFunc = func(num protowire.Number, typ protowire.Type, v uint64, s []byte) error

// WalkFields calls fn for every field of a protobuf message. Unknown fields reach fn too, which
// ignores them by number. Malformed wire data (bad tag, truncated value, group types) is bad(what),
// so each service answers with its own error.
func WalkFields(p []byte, bad func(what string) error, fn FieldFunc) error {
	for len(p) > 0 {
		num, typ, n := protowire.ConsumeTag(p) // refuses field numbers below 1 itself
		if n < 0 {
			return bad("protobuf tag")
		}
		p = p[n:]
		var v uint64
		var s []byte
		switch typ {
		case protowire.VarintType:
			v, n = protowire.ConsumeVarint(p)
		case protowire.BytesType:
			s, n = protowire.ConsumeBytes(p)
		case protowire.Fixed32Type:
			var x uint32
			x, n = protowire.ConsumeFixed32(p)
			v = uint64(x)
		case protowire.Fixed64Type:
			v, n = protowire.ConsumeFixed64(p)
		default:
			return bad("protobuf wire type")
		}
		if n < 0 {
			return bad("protobuf value")
		}
		p = p[n:]
		if err := fn(num, typ, v, s); err != nil {
			return err
		}
	}
	return nil
}
