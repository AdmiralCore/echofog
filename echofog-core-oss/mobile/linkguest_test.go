package mobile

import (
	"bytes"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/tyler-smith/go-bip39"

	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// MULTIDEVICE-2B-5: a phone that is a new device runs a guest, takes the package, and starts as the device the main one listed.
func TestAPhoneThatIsANewDeviceLinksThroughAGuest(t *testing.T) {
	const phrase = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	ss := &xorStore{}
	dir, guestDir := t.TempDir(), t.TempDir()+"/guest"

	if err := LinkGuestStart(guestDir, &fakeCallbacks{}); err != nil {
		t.Fatal(err)
	}
	a, err := guestApp()
	if err != nil {
		t.Fatal(err)
	}
	if err := LinkGuestSetCountry("UA"); err != nil {
		t.Fatal(err)
	}
	// a test has no server to hold the queue of the guest: the guest says so until it has one
	if text, err := LinkGuestInvitation(); err != nil || text != "" {
		t.Fatalf("an invitation without a queue: %q %v", text, err)
	}
	a.SetGuestIntroForTest(func(time.Time) ([]byte, error) { return []byte("the link of the guest"), nil })
	text, err := LinkGuestInvitation()
	if err != nil || text == "" {
		t.Fatalf("invitation: %q %v", text, err)
	}
	if again, _ := LinkGuestInvitation(); again != text {
		t.Fatal("the invitation changed")
	}
	if _, err := os.Stat(guestDir); err != nil {
		t.Fatalf("the guest has no directory: %v", err)
	}
	// the main device: reads the invitation, writes letters that reach the guest
	inv, err := devlink.ParseInvitation(text)
	if err != nil {
		t.Fatal(err)
	}
	out := &devlink.Outbox{Send: func(s string) error { a.TakeLinkLetter([32]byte{5}, s); return nil }}
	var reg devlink.Registry
	approval, err := reg.Scan(text, out, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, err := LinkGuestCode()
	if err != nil || code == "" || code != approval.Code() {
		t.Fatalf("codes %q %q: %v", code, approval.Code(), err)
	}
	if st, _ := LinkGuestReceive(dir, guestDir, ss); st != "" {
		t.Fatal("a package came before the person confirmed the codes")
	}
	if err := LinkGuestMatched(true); err != nil {
		t.Fatal(err)
	}

	mainAcct, err := identity.FromClientMnemonic(phrase, "")
	if err != nil {
		t.Fatal(err)
	}
	mainDev, _ := identity.NewDevice()
	first, _ := mainAcct.SealSingleDeviceList(mainDev, 1, time.Now())
	known, err := objects.VerifyDeviceList(first, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	key, err := keys.Parse(inv.Device)
	if err != nil {
		t.Fatal(err)
	}
	list, err := mainAcct.IssueDeviceListFor(known, key, time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	node := mainAcct.NodeID()
	friend := hex.EncodeToString(bytes.Repeat([]byte{7}, 32))
	copyJSON := `{"v":1,"account":"` + hex.EncodeToString(node[:]) + `","at":1,"name":"Аня","contacts":[{"n":"` + friend + `","a":"Борис"}]}`
	pk := &devlink.Package{Root: bip39.NewSeed(phrase, ""), Copy: []byte(copyJSON), List: list}
	if err := approval.Send(out, pk, true, time.Now()); err != nil {
		t.Fatal(err)
	}

	got, err := LinkGuestReceive(dir, guestDir, ss)
	if err != nil || got != "copy" {
		t.Fatalf("receive: %q %v", got, err)
	}
	if _, err := os.Stat(guestDir); err == nil {
		t.Fatal("the guest directory stays")
	}
	if !LinkedProfile(dir) {
		t.Fatal("no linked profile was made")
	}
	if _, err := LinkGuestCode(); err == nil {
		t.Fatal("a guest runs after the package")
	}

	// the real start: the account of the main device, the device of the invitation, not the one that writes, the copy taken in
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	defer func() { _ = Stop() }()
	self := call(t, "self", "{}")["node"].(string)
	if self != hex.EncodeToString(node[:]) {
		t.Fatalf("another account: %s", self)
	}
	mu.Lock()
	i := cur
	mu.Unlock()
	if got, err := i.chosenCountry(); err != nil || got != "ua" {
		t.Fatalf("the country said to the guest is not the profile's: %q %v", got, err)
	}
	if !bytes.Equal(i.device.Public(), inv.Device) {
		t.Fatal("the device is not the one of the invitation")
	}
	if st := i.app.DeviceState(); st.Primary || !st.ReadOnly {
		t.Fatalf("a linked phone writes: %+v", st)
	}
	if cs, err := i.app.Contacts(); err != nil || len(cs) != 1 || cs[0].Alias != "Борис" {
		t.Fatalf("the copy was not taken in: %v %v", cs, err)
	}
	if _, err := os.Stat(dir + "/" + linkSeedFile); err == nil {
		t.Fatal("the seed stays on disk")
	}
}
