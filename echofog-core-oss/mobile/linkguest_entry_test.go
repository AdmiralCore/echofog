package mobile

import (
	"testing"
	"time"
)

// A build carries no official entry list, so a new device has no server until the person names one: with
// the line the guest finds its server and has an invitation, and the profile made from the link keeps it.
func TestTheGuestOfANewDeviceGetsAServerFromTheNamedEntry(t *testing.T) {
	_, line := entryHost(t)
	guestDir := t.TempDir() + "/guest"
	if err := LinkGuestStart(guestDir, &fakeCallbacks{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { LinkGuestCancel(guestDir) })
	if err := LinkGuestAddEntry("not an entry"); err == nil {
		t.Fatal("a line that names no node was taken")
	}
	if err := LinkGuestAddEntry(" " + line + "\n"); err != nil {
		t.Fatal(err)
	}
	var text string
	for end := time.Now().Add(60 * time.Second); text == "" && time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		var err error
		if text, err = LinkGuestInvitation(); err != nil {
			t.Fatal(err)
		}
	}
	if text == "" {
		t.Fatal("no invitation with an entry node")
	}
	if len(guestEntries()) == 0 {
		t.Fatal("the entry of the guest would not reach the new profile")
	}
}
