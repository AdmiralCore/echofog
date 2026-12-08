package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/services/call/door"
)

// B9: epoch 0 of a call with a door is random, not derived from anything the room's link carries.
func TestTheKeyOfACallWithADoorIsRandomNotDerivedFromTheRoom(t *testing.T) {
	id := "d1." + strings.Repeat("a", 64)
	if !door.ValidID(id) {
		t.Fatal("test setup")
	}
	r1, k1, err := roomOf(id)
	if err != nil {
		t.Fatal(err)
	}
	r2, k2, _ := roomOf(id)
	if r1 != id || r2 != id {
		t.Fatalf("a door call's id is the call layer's id: %q", r1)
	}
	if bytes.Equal(k1, k2) || len(k1) != 32 {
		t.Fatal("the key must be fresh every time and 32 bytes: nothing may derive it")
	}
	// an ordinary call keeps deriving its room from the invite
	o1, ok1, _ := roomOf("call_secret")
	o2, ok2, _ := roomOf("call_secret")
	if o1 != o2 || !bytes.Equal(ok1, ok2) {
		t.Fatal("an ordinary call's room is the same for everybody who holds the invite")
	}
}

// B41: the registry carries the door's members and kinds, and a reader built on the registry takes them.
func TestDoorKindsAreInTheRegistry(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "docs", "protocol", "v2", "call-events.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, want := range []string{"`dv`", "`sl`", "`kp`", "`ch`", "`tk`", "`knock`", "`knockcancel`", "`admit`", "calldoor", "`door` and `knock` are reserved", "exactly as in the table"} {
		if !strings.Contains(doc, want) {
			t.Errorf("call-events.md does not carry %s", want)
		}
	}
	id := "d1." + strings.Repeat("a", 64)
	for _, md := range []string{
		`fogcall2:{"v":1,"k":"knock","g":"g","r":"r","c":"` + id + `","kp":"` + strings.Repeat("b", 64) + `","ch":"` + strings.Repeat("c", 32) + `"}`,
		`fogcall2:{"v":1,"k":"knockcancel","g":"g","r":"r","c":"` + id + `"}`,
		`fogcall2:{"v":1,"k":"admit","g":"g","r":"r","c":"` + id + `","tk":"AAAA"}`,
	} {
		if _, _, ok := parseCallWire(builtinEvents, md); !ok {
			t.Errorf("a reader built on the registry must take %s", md)
		}
	}
}

// the door's three kinds never reach the log: OnGroupCall takes them as call announcements (TestDoorMessagesNeverChangeTheLog
// holds the behaviour); here, that the three kinds are door kinds and not registry events
func TestDoorKindsAreNotEventsOfTheRegistry(t *testing.T) {
	for _, k := range []string{"knock", "knockcancel", "admit"} {
		if builtinEvents.types[k] != nil {
			t.Errorf("%s is a door kind, not an ephemeral event of the registry", k)
		}
	}
}
