package app_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/devlink"
)

var mainNode = [32]byte{5}

// MULTIDEVICE-2B-4: the guest part of a new device: invitation, letters in, package out.

func (f *fakeRuntime) LinkIntro(string, time.Time, bool) ([]byte, error) {
	return []byte("the link of the guest"), nil
}

// A guest node takes the letters of a main device, shows the code, and gives the package out with the device key of its
// invitation: the same key the main device put into the list.
func TestAGuestTakesALinkingFromLettersAndHandsTheDeviceKeyOut(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	guest := ns[1].app
	text, err := guest.GuestBegin()
	if err != nil {
		t.Fatal(err)
	}
	inv, err := devlink.ParseInvitation(text)
	if err != nil || len(inv.GuestIntro) == 0 {
		t.Fatalf("invitation: %v", err)
	}
	// the main device: the letters go straight into the guest's app, as they would come out of its mailbox
	letters := 0
	out := &devlink.Outbox{Send: func(s string) error {
		letters++
		if !guest.TakeLinkLetter(mainNode, s) {
			t.Fatal("a letter of the channel was not taken")
		}
		return nil
	}}
	var reg devlink.Registry
	approval, err := reg.Scan(text, out, ns[1].world.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, err := guest.GuestCode()
	if err != nil || code == "" || code != approval.Code() {
		t.Fatalf("codes: %q and %q (%v)", code, approval.Code(), err)
	}
	if _, ok, _ := guest.GuestReceive(); ok {
		t.Fatal("a package came before the person confirmed the codes")
	}
	if err := guest.GuestMatched(true); err != nil {
		t.Fatal(err)
	}
	pk := &devlink.Package{Root: bytes.Repeat([]byte{9}, 64), Copy: []byte("copy"), List: []byte("list")}
	if err := approval.Send(out, pk, true, ns[1].world.clk.Now()); err != nil {
		t.Fatal(err)
	}
	got, ok, err := guest.GuestReceive()
	if err != nil || !ok {
		t.Fatalf("package: %v %v", ok, err)
	}
	if !bytes.Equal(got.Root, pk.Root) || string(got.Copy) != "copy" || string(got.List) != "list" || len(got.Device) != 96 {
		t.Fatalf("package: root %d copy %q list %q device %d", len(got.Root), got.Copy, got.List, len(got.Device))
	}
	// the guest is wiped: nothing more to take, no second package
	if _, err := guest.GuestCode(); err == nil {
		t.Fatal("the guest lives after the package")
	}
}

// Only a node that waits for a link takes the letters of the channel; on any other the text is an ordinary one.
func TestOnlyAWaitingGuestTakesLettersOfTheChannel(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	other, guest := ns[0].app, ns[1].app
	if other.TakeLinkLetter(mainNode, "hello") || other.TakeLinkLetter(mainNode, "fogl1|x|0/1|AAAA") {
		t.Fatal("a node that waits for nothing took a text")
	}
	if _, err := guest.GuestBegin(); err != nil {
		t.Fatal(err)
	}
	if guest.TakeLinkLetter(mainNode, "hello") || guest.TakeLinkLetter(mainNode, "fogl1") {
		t.Fatal("an ordinary text was taken as a letter")
	}
	if !guest.TakeLinkLetter(mainNode, "fogl1|x|0/1|AAAA") {
		t.Fatal("a guest with an invitation did not take a letter")
	}
	if guest.TakeLinkLetter([32]byte{9}, "fogl1|x|0/1|AAAA") {
		t.Fatal("a letter of another sender was taken: the first sender is the only one")
	}
}

// Without a confirmed code the package is not opened; a refusal wipes the guest.
func TestAGuestThatRefusesTheCodeIsGone(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	guest := ns[1].app
	text, err := guest.GuestBegin()
	if err != nil {
		t.Fatal(err)
	}
	out := &devlink.Outbox{Send: func(s string) error { guest.TakeLinkLetter(mainNode, s); return nil }}
	var reg devlink.Registry
	if _, err := reg.Scan(text, out, ns[1].world.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if code, _ := guest.GuestCode(); code == "" {
		t.Fatal("no code")
	}
	if err := guest.GuestMatched(false); err != nil {
		t.Fatal(err)
	}
	if _, err := guest.GuestCode(); err == nil {
		t.Fatal("the guest lives after a refusal")
	}
}
