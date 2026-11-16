package app

import (
	"encoding/base64"
	"strings"
	"testing"
)

func wkOf(b byte) string {
	k := make([]byte, 32)
	for i := range k {
		k[i] = b
	}
	return base64.RawURLEncoding.EncodeToString(k)
}

// R37: the key is the one of the announcement with the greatest sender timestamp, never the latest to arrive.
func TestWhisperKeyIsTheNewestAnnouncementNotTheLatestToArrive(t *testing.T) {
	a := &App{}
	g := &gcall{}
	a.noteWhisper(g, &callWire{WV: 1, WK: wkOf(1)}, "aa", 100, false)
	a.noteWhisper(g, &callWire{WV: 1, WK: wkOf(3)}, "aa", 300, false)
	a.noteWhisper(g, &callWire{WV: 1, WK: wkOf(2)}, "aa", 200, false) // an old alive delivered late
	if got := g.whisper["aa"].key[0]; got != 3 {
		t.Fatalf("key = %d, want 3: a late old announcement rolled wk back", got)
	}
	// a member that stops announcing whisper loses its key, unless the message without it is the old one
	a.noteWhisper(g, &callWire{}, "aa", 100, false)
	if _, ok := g.whisper["aa"]; !ok {
		t.Fatal("an old announcement without wv removed a newer key")
	}
	a.noteWhisper(g, &callWire{}, "aa", 400, false)
	if _, ok := g.whisper["aa"]; ok {
		t.Fatal("a newer announcement without wv left the key")
	}
}

func TestWhisperIgnoresMalformedKeysAndBoundsTheBook(t *testing.T) {
	a := &App{}
	g := &gcall{}
	for _, w := range []callWire{
		{WV: 2, WK: wkOf(1)}, // a version this build does not know
		{WV: 1, WK: ""},
		{WV: 1, WK: wkOf(1)[:42]},
		{WV: 1, WK: wkOf(1) + "A"},
		{WV: 1, WK: strings.Repeat("!", 43)},
		{WV: 0, WK: wkOf(1)}, // a key with no version
	} {
		w := w
		a.noteWhisper(g, &w, "bb", 10, false)
	}
	if len(g.whisper) != 0 {
		t.Fatalf("a malformed announcement left %d keys", len(g.whisper))
	}
	for i := 0; i < maxWhisperKeys+50; i++ {
		a.noteWhisper(g, &callWire{WV: 1, WK: wkOf(1)}, strings.Repeat("a", 4)+string(rune('A'+i%26))+strings.Repeat("b", i/26), 10, false)
	}
	if len(g.whisper) > maxWhisperKeys {
		t.Fatalf("%d keys held, the bound is %d", len(g.whisper), maxWhisperKeys)
	}
}

func TestAModeratorsAnnouncementTellsTheRoomState(t *testing.T) {
	a := &App{}
	g := &gcall{}
	a.noteWhisper(g, &callWire{}, "cc", 1, false)
	if g.heardMod {
		t.Fatal("an ordinary member's announcement counted as the room's state")
	}
	a.noteWhisper(g, &callWire{}, "dd", 1, true)
	if !g.heardMod {
		t.Fatal("a moderator's announcement did not count as the room's state")
	}
}

// vwhisper.md §4: wv and wk are registry members, read by their exact key.
func TestWhisperMembersAreInTheRegistryAndReadByExactKey(t *testing.T) {
	if !knownSwitch("whisper") {
		t.Fatal("whisper is not a room switch")
	}
	good := `fogcall2:{"v":1,"k":"alive","g":"g","c":"call_x","o":"` + strings.Repeat("a", 64) + `","wv":1,"wk":"` + wkOf(7) + `"}`
	w, _, ok := parseCallWire(good)
	if !ok || w.WV != 1 || w.WK != wkOf(7) {
		t.Fatalf("parse = %+v, %v", w, ok)
	}
	for _, bad := range []string{
		strings.Replace(good, `"wk"`, `"Wk"`, 1),
		strings.Replace(good, `"wv"`, `"WV"`, 1),
	} {
		if _, _, ok := parseCallWire(bad); ok {
			t.Fatalf("a member under another spelling was read: %s", bad)
		}
	}
}

func TestDecodeWK(t *testing.T) {
	if _, ok := decodeWK(wkOf(9)); !ok {
		t.Fatal("a valid wk was refused")
	}
	for _, s := range []string{"", "abc", wkOf(9)[:42], wkOf(9) + "=", strings.Repeat("-", 43), strings.Repeat("a", 44)} {
		if k, ok := decodeWK(s); ok && s != strings.Repeat("-", 43) {
			t.Fatalf("decodeWK(%q) = %x, want refusal", s, k)
		}
	}
}
