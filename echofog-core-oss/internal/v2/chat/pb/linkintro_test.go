package chatpb

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

func goodLinkIntro() *LinkIntro {
	return &LinkIntro{Devices: fill(300, 1), Prekeys: fill(1700, 2), Anchors: fill(400, 3), Queue: queueRef(QueueRole_QUEUE_ROLE_LINK)}
}

func TestParseLinkIntro(t *testing.T) {
	got, err := ParseLinkIntro(mustMarshal(t, goodLinkIntro()))
	if err != nil || !bytes.Equal(got.GetPrekeys(), fill(1700, 2)) || got.GetQueue().GetRole() != QueueRole_QUEUE_ROLE_LINK {
		t.Fatalf("a good link intro: %v %v", got, err)
	}
	for name, spoil := range map[string]func(*LinkIntro){
		"no devices":             func(in *LinkIntro) { in.Devices = nil },
		"no prekeys":             func(in *LinkIntro) { in.Prekeys = nil },
		"no anchors":             func(in *LinkIntro) { in.Anchors = nil },
		"no queue":               func(in *LinkIntro) { in.Queue = nil },
		"a private queue":        func(in *LinkIntro) { in.Queue = queueRef(QueueRole_QUEUE_ROLE_PRIVATE) },
		"a queue without an end": func(in *LinkIntro) { in.Queue.NotAfter = 0 },
		"a short queue ID":       func(in *LinkIntro) { in.Queue.Queue = fill(15, 1) },
		"long devices":           func(in *LinkIntro) { in.Devices = fill(MaxIntro+1, 1) },
		"long prekeys":           func(in *LinkIntro) { in.Prekeys = fill(MaxIntro+1, 1) },
		"long anchors":           func(in *LinkIntro) { in.Anchors = fill(MaxIntroAnchors+1, 1) },
		"above 8192 in all": func(in *LinkIntro) {
			in.Devices, in.Prekeys = fill(MaxIntro, 1), fill(MaxIntro, 2)
		},
	} {
		in := goodLinkIntro()
		spoil(in)
		if _, err := ParseLinkIntro(mustMarshal(t, in)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if _, err := ParseLinkIntro([]byte{0xff, 0xff}); err == nil {
		t.Error("bytes that are no message: taken")
	}
}

// The hash of a card version covers the device list and the anchors, and not the prekeys.
func TestCardHash(t *testing.T) {
	want := sha256.Sum256(append(append([]byte("echofog/card-hash"), "devices"...), "anchors"...))
	if got := CardHash([]byte("devices"), []byte("anchors")); !bytes.Equal(got, want[:CardHashLen]) {
		t.Fatalf("%x", got)
	}
	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "docs", "protocol", "v2", "registries.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), "| `"+CardHashLabel+"` |") {
		t.Errorf("registries.md does not list %s", CardHashLabel)
	}
	_ = objects.MaxLinkIntro
}
