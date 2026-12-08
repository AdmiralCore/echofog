package mobile

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// A build with no official entry list leaves a new device without a server until the person names one: with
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

// With the list of the build the person names no node. The guest still needs what the first start needs, the
// country: without it the route rules keep the entries of the list unused.
func TestTheGuestGetsInThroughTheListOfTheBuild(t *testing.T) {
	_, line := entryHost(t)
	s, err := keys.NewEd25519Signer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := bootstrap.SealList(s, 1, uint64(time.Now().Add(24*time.Hour).Unix()), line+"\n")
	if err != nil {
		t.Fatal(err)
	}
	list, trusted := officialList, bootstrap.ListKeys
	officialList, bootstrap.ListKeys = func() []byte { return raw }, []keys.AKey{s.Public()}
	t.Cleanup(func() { officialList, bootstrap.ListKeys = list, trusted })
	guestDir := t.TempDir() + "/guest"
	if err := LinkGuestStart(guestDir, &fakeCallbacks{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { LinkGuestCancel(guestDir) })
	if err := LinkGuestSetCountry("UA"); err != nil {
		t.Fatal(err)
	}
	var text string
	for end := time.Now().Add(30 * time.Second); text == "" && time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if text, err = LinkGuestInvitation(); err != nil {
			t.Fatal(err)
		}
	}
	if text == "" {
		t.Fatal("no invitation with the list of the build")
	}
	if got := guestCountry(); got != "ua" {
		t.Fatalf("the country the new profile would get: %q", got)
	}
}
