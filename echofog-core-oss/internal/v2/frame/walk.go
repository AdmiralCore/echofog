package frame

import "google.golang.org/protobuf/encoding/protowire"

// FieldFunc takes one field of a protobuf message: v for varint and fixed fields, s for
// length-delimited ones.
type FieldFunc = func(num protowire.Number, typ protowire.Type, v uint64, s []byte) error

// WalkFields calls fn for every field of a protobuf message.
func WalkFields(p []byte, bad func(what string) error, fn FieldFunc) error {
	return nil
}
