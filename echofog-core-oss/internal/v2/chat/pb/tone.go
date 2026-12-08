package chatpb

import (
	"encoding/json"
	"strings"
)

// This file is the Go side of docs/protocol/v2/tones.md. A tone is a member of the same `metadata`
// JSON object that carries a drawing (doodle.go): `{"tone":"whisper"}`. The proto itself is
// unchanged. A reader that does not know a tone, or gets a malformed one, shows the message text,
// as an older client does.

// The nine tone codes of tones.md §2. The name is the code: there are no numeric codes on the wire.
const (
	ToneWhisper = "whisper"
	ToneShout   = "shout"
	ToneCry     = "cry"
	ToneSad     = "sad"
	ToneScared  = "scared"
	ToneJoy     = "joy"
	ToneSarcasm = "sarcasm"
	ToneLove    = "love"
	ToneMystic  = "mystic"
)

// toneOrder is the order the interface offers them in, quietest first.
var toneOrder = []string{
	ToneWhisper, ToneShout, ToneCry, ToneSad, ToneScared, ToneJoy, ToneSarcasm, ToneLove, ToneMystic,
}

// toneSet answers IsTone without a scan.
var toneSet = func() map[string]bool {
	m := make(map[string]bool, len(toneOrder))
	for _, n := range toneOrder {
		m[n] = true
	}
	return m
}()

// ToneNames returns the nine codes. The caller may change the slice.
func ToneNames() []string { return append([]string(nil), toneOrder...) }

// IsTone reports whether name is one of the nine codes. Names are exact and case-sensitive.
func IsTone(name string) bool { return toneSet[name] }

// ToneOf reads the optional tone out of a metadata string. It returns "" and false when there is
// no tone, the tone is not a JSON string, or it is not one of the nine codes: such a message is
// ordinary text, never an error. Other top-level members, such as a drawing, are not touched.
func ToneOf(meta string) (string, bool) {
	if strings.TrimSpace(meta) == "" {
		return "", false
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(meta), &top); err != nil {
		return "", false
	}
	raw, found := top["tone"]
	if !found {
		return "", false
	}
	var name string
	if err := json.Unmarshal(raw, &name); err != nil {
		return "", false
	}
	if !IsTone(name) {
		return "", false
	}
	return name, true
}
