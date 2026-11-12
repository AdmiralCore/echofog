package chatpb

// This file is the Go side of docs/protocol/v2/tones.md. The tone is a member of the same metadata
// JSON object that carries a drawing; the proto itself is unchanged. A reader that does not know a
// tone shows the message text, as an older client does.

// Tone names (stub of the red commit): the nine codes of tones.md §2.
func ToneNames() []string { return nil }

// IsTone reports whether name is one of the nine codes.
func IsTone(name string) bool { return false }

// ToneOf reads the optional tone out of a metadata string. It returns "" and false when the tone is
// absent or not one this version knows: such a message is ordinary text, never an error.
func ToneOf(meta string) (string, bool) { return "", false }
