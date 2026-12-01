package app_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// ---- sound reactions (MSG-SOUNDREACT-1) ---------------------------------------------------------------------

func oggPage(typ byte, granule uint64, seq uint32, payload []byte) []byte {
	var b bytes.Buffer
	b.WriteString("OggS")
	b.WriteByte(0)
	b.WriteByte(typ)
	_ = binary.Write(&b, binary.LittleEndian, granule)
	_ = binary.Write(&b, binary.LittleEndian, uint32(7))
	_ = binary.Write(&b, binary.LittleEndian, seq)
	_ = binary.Write(&b, binary.LittleEndian, uint32(0))
	b.WriteByte(1)
	b.WriteByte(byte(len(payload)))
	b.Write(payload)
	return b.Bytes()
}

func opusClip(ms int) []byte {
	head := append([]byte("OpusHead"), 1, 1, 0x38, 0x01, 0x80, 0xBB, 0, 0, 0, 0, 0)
	return append(oggPage(0x02, 0, 0, head), oggPage(0x04, uint64(ms)*48+312, 1, make([]byte, 100))...)
}

func TestAManagerSetsASoundAndTheMembersHearOfIt(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	clip := opusClip(900)
	if err := alice.app.GroupSound(ctx, id, "🎉", clip); err != nil {
		t.Fatalf("the owner's sound: %v", err)
	}
	w.drain()
	for name, n := range map[string]*gNode{"alice": alice, "bob": bob} {
		got, err := n.app.GroupSounds(id)
		if err != nil || len(got) != 1 || got[0].Emoji != "🎉" || got[0].DurMs != 900 || !bytes.Equal(got[0].Audio, clip) {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	// a member without the right is refused by the receiver, and by the sender's own check
	if err := bob.app.GroupSound(ctx, id, "🔔", clip); err == nil {
		t.Fatal("a member without the Manage right set a sound")
	}
	w.drain()
	if got, _ := alice.app.GroupSounds(id); len(got) != 1 {
		t.Fatalf("the owner's set changed: %+v", got)
	}
	// a file the receivers would refuse is refused before it is sent
	for name, bad := range map[string][]byte{"too long": opusClip(5000), "not opus": bytes.Repeat([]byte{0xFF, 0xFB}, 500), "empty emoji": opusClip(500)} {
		emoji := "🔔"
		if name == "empty emoji" {
			emoji = ""
		}
		if err := alice.app.GroupSound(ctx, id, emoji, bad); !errors.Is(err, app.ErrSoundRequest) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// and taking it away
	if err := alice.app.GroupSound(ctx, id, "🎉", nil); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got, _ := bob.app.GroupSounds(id); len(got) != 0 {
		t.Fatalf("the sound stayed: %+v", got)
	}
}
