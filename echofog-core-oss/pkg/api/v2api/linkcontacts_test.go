package v2api

import (
	"encoding/hex"
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A node as the hosts build it: what its runtime says of letters by links reaches the app layer.
func TestAComposedNodeTellsTheAppOfLettersByLinks(t *testing.T) {
	c, err := Compose(newHost(t, nil).cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var told []app.NoticeKind
	defer c.App.Subscribe(func(n app.Notice) { told = append(told, n.Kind) })()

	c.Runtime.TellLinkLetter([32]byte{7}, false)
	cs, err := c.App.Contacts()
	if err != nil || len(cs) != 1 || cs[0].Node != hex.EncodeToString(append([]byte{7}, make([]byte, 31)...)) {
		t.Fatalf("after a letter by a personal link: %+v, %v", cs, err)
	}
	c.Runtime.TellLinkLetter([32]byte{8}, true)
	if cs, _ = c.App.Contacts(); len(cs) != 1 || !slices.Contains(told, app.NoticeLinkRequest) {
		t.Fatalf("after a letter by the public link: %+v, notices %v", cs, told)
	}
}

// The chat port the app layer of a composed node has can forget an introduction.
func TestTheChatPortOfAComposedNodeForgetsIntroductions(t *testing.T) {
	var port any = LazyChat{Ref: &RuntimeRef{}}
	f, ok := port.(interface{ ForgetIntro([32]byte) })
	if !ok {
		t.Fatal("a dismissed request keeps its queues")
	}
	f.ForgetIntro([32]byte{1}) // before the runtime is there: nothing to forget
}
