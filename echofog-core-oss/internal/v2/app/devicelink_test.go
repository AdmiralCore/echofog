package app_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"google.golang.org/protobuf/proto"
)

// MULTIDEVICE-2-LINK: the main device links a new one.

func (f *fakeRuntime) DeviceRole() identity.Role {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.role == nil {
		return identity.Role{Primary: true, Writer: true, Listed: true, Devices: 1}
	}
	return *f.role
}
func (f *fakeRuntime) MakeDevicePrimary() error { return nil }
func (f *fakeRuntime) OfferLink(account [32]byte, _ *chatpb.LinkIntro) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.offered = append(f.offered, account)
	return nil
}
func (f *fakeRuntime) AddLinkedDevice(key []byte) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.linked = append(f.linked, append([]byte(nil), key...))
	return []byte("the new list"), nil
}

type linkChan struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (c *linkChan) Put(n string, b []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string][]byte{}
	}
	c.m[n] = append([]byte(nil), b...)
	return nil
}
func (c *linkChan) Get(n string) ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.m[n]
	return b, ok, nil
}

func TestTheMainDeviceLinksANewOneAndTheLifeOfTheAccountComesAlong(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	ctx := context.Background()
	ch := &linkChan{}
	alice.app.SetLinkChannelForTest(ch)
	alice.app.SetLinkRootForTest(func() ([]byte, error) { return []byte("the root of the tree"), nil })
	now := alice.world.clk.Now()

	newKey := []byte("the key of the new device")
	pending, err := devlink.Begin(newKey, now)
	if err != nil {
		t.Fatal(err)
	}
	code, err := alice.app.LinkScan(pending.Invitation().String())
	if err != nil {
		t.Fatal(err)
	}
	if shown, err := pending.Poll(ch, now); err != nil || shown != code {
		t.Fatalf("codes differ: new %q, main %q (%v)", shown, code, err)
	}
	if err := alice.app.LinkConfirm(ctx, true, alice.app.LinkCodeForTest(), ""); err != nil {
		t.Fatal(err)
	}
	pending.Matched(true)
	pk, ok, err := pending.Receive(ch, now)
	if err != nil || !ok {
		t.Fatalf("package: %v %v", ok, err)
	}
	if string(pk.Root) != "the root of the tree" || string(pk.List) != "the new list" {
		t.Fatalf("package: %q %q", pk.Root, pk.List)
	}
	if rt := alice.rig.rt; len(rt.linked) != 1 || string(rt.linked[0]) != string(newKey) {
		t.Fatalf("devices added to the list: %q", rt.linked)
	}
	// the copy in the package brings the contacts and the profile to the new device
	fresh := freshOf(t, alice)
	res, err := fresh.ApplyAccountCopyPlain(ctx, pk.Copy)
	if err != nil || res.Contacts != 2 || !res.Profile || len(res.Spaces) != 2 {
		t.Fatalf("what came with the package: %+v, %v", res, err)
	}
	// the invitation works once
	if _, err := alice.app.LinkScan(pending.Invitation().String()); !errors.Is(err, devlink.ErrReplay) {
		t.Fatalf("the invitation again: %v", err)
	}
}

func TestSayingNoLinksNothing(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	ch := &linkChan{}
	alice.app.SetLinkChannelForTest(ch)
	alice.app.SetLinkRootForTest(func() ([]byte, error) { return []byte("the root of the tree"), nil })
	now := alice.world.clk.Now()
	pending, _ := devlink.Begin([]byte("k"), now)
	if _, err := alice.app.LinkScan(pending.Invitation().String()); err != nil {
		t.Fatal(err)
	}
	if err := alice.app.LinkConfirm(context.Background(), false, alice.app.LinkCodeForTest(), ""); err != nil {
		t.Fatal(err)
	}
	if len(alice.rig.rt.linked) != 0 {
		t.Fatal("a device was listed after a no")
	}
	pending.Poll(ch, now)
	pending.Matched(true)
	if _, ok, _ := pending.Receive(ch, now); ok {
		t.Fatal("a package came after a no")
	}
	if err := alice.app.LinkConfirm(context.Background(), true, alice.app.LinkCodeForTest(), ""); !errors.Is(err, app.ErrNoLinking) {
		t.Fatalf("a second answer: %v", err)
	}
}

func TestAnExpiredInvitationAndASecondDeviceLinkNothing(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	alice.app.SetLinkChannelForTest(&linkChan{})
	alice.app.SetLinkRootForTest(func() ([]byte, error) { return []byte("the root of the tree"), nil })
	now := alice.world.clk.Now()
	old, _ := devlink.Begin([]byte("k"), now.Add(-time.Hour))
	if _, err := alice.app.LinkScan(old.Invitation().String()); !errors.Is(err, devlink.ErrExpired) {
		t.Fatalf("an old invitation: %v", err)
	}
	// this device only reads: it does not link
	alice.rig.rt.mu.Lock()
	alice.rig.rt.role = &identity.Role{Listed: true, Devices: 2}
	alice.rig.rt.mu.Unlock()
	fresh, _ := devlink.Begin([]byte("k"), now)
	if _, err := alice.app.LinkScan(fresh.Invitation().String()); !errors.Is(err, app.ErrNotPrimaryDevice) {
		t.Fatalf("a read-only device linked: %v", err)
	}
}

// An invitation that names a guest node whose link is not a valid one is refused: nothing is taken in, nothing is written.
func TestAGuestInvitationWithABadLinkIsRefused(t *testing.T) {
	w, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	alice.app.SetLinkRootForTest(func() ([]byte, error) { return []byte("the root of the tree"), nil })
	alice.app.SetChatForTest(&gPort{w: alice.world, self: alice.node})
	now := alice.world.clk.Now()
	intro, err := proto.Marshal(&chatpb.LinkIntro{Devices: []byte("devices")})
	if err != nil {
		t.Fatal(err)
	}
	pending, _ := devlink.Begin([]byte("k"), now)
	pending.SetGuest(bytes.Repeat([]byte{0x42}, 32), intro)
	if _, err := alice.app.LinkScan(pending.Invitation().String()); !errors.Is(err, devlink.ErrInvite) {
		t.Fatalf("a bad link of the guest: %v", err)
	}
	if len(alice.rig.rt.offered) != 0 {
		t.Fatal("a bad link was taken in")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range w.sentLog {
		if strings.HasPrefix(l.pm.GetText(), "fogl1|") {
			t.Fatal("a letter went out")
		}
	}
}

// a channel that fails a number of writes, and refuses a blob over a size
type flakyChan struct {
	linkChan
	fail  int
	limit int
}

func (c *flakyChan) Put(n string, b []byte) error {
	if c.fail > 0 && len(b) > 40 { // not the offer: the package
		c.fail--
		return errors.New("the relay is away")
	}
	if c.limit > 0 && len(b) > c.limit {
		return devlink.ErrTooLarge
	}
	return c.linkChan.Put(n, b)
}

func link(t *testing.T, alice *gNode, ch devlink.Channel) (*devlink.Pending, time.Time) {
	t.Helper()
	alice.app.SetLinkChannelForTest(ch)
	alice.app.SetLinkRootForTest(func() ([]byte, error) { return []byte("the root of the tree"), nil })
	now := alice.world.clk.Now()
	pending, _ := devlink.Begin([]byte("the new key"), now)
	if _, err := alice.app.LinkScan(pending.Invitation().String()); err != nil {
		t.Fatal(err)
	}
	if _, err := pending.Poll(ch, now); err != nil {
		t.Fatal(err)
	}
	pending.Matched(true)
	return pending, now
}

// A package that could not be sent does not use the linking up: the person says yes again and it goes.
func TestAFailedSendCanBeTriedAgain(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	ch := &flakyChan{fail: 1}
	pending, now := link(t, alice, ch)
	if err := alice.app.LinkConfirm(context.Background(), true, alice.app.LinkCodeForTest(), ""); err == nil {
		t.Fatal("a failed send said nothing")
	}
	if _, ok, _ := pending.Receive(ch, now); ok {
		t.Fatal("a package arrived from a failed send")
	}
	if err := alice.app.LinkConfirm(context.Background(), true, alice.app.LinkCodeForTest(), ""); err != nil {
		t.Fatalf("the second yes: %v", err)
	}
	pk, ok, err := pending.Receive(ch, now)
	if err != nil || !ok || string(pk.Root) != "the root of the tree" {
		t.Fatalf("package after the retry: %v %v", ok, err)
	}
	if got := len(alice.rig.rt.linked); got != 2 {
		t.Fatalf("the device was listed %d times (the list itself keeps one entry)", got)
	}
	if err := alice.app.LinkConfirm(context.Background(), true, alice.app.LinkCodeForTest(), ""); !errors.Is(err, app.ErrNoLinking) {
		t.Fatalf("a third yes after the package went: %v", err)
	}
}

// A copy of the account that is too big for the channel is left out: the root and the list still go.
func TestACopyTooBigForTheChannelIsLeftOut(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	ch := &flakyChan{limit: 600} // the sealed package of a copy of this account is larger
	pending, now := link(t, alice, ch)
	if err := alice.app.LinkConfirm(context.Background(), true, alice.app.LinkCodeForTest(), ""); err != nil {
		t.Fatal(err)
	}
	pk, ok, err := pending.Receive(ch, now)
	if err != nil || !ok {
		t.Fatalf("package: %v %v", ok, err)
	}
	if len(pk.Copy) != 0 || string(pk.Root) != "the root of the tree" || string(pk.List) != "the new list" {
		t.Fatalf("the package: copy %d bytes, root %q, list %q", len(pk.Copy), pk.Root, pk.List)
	}
}

// A listed device writes in its own lane, so it shows no read-only banner; one the list does not hold does.
func TestAListedDeviceShowsNoReadOnlyBanner(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	role := func(r identity.Role) {
		alice.rig.rt.mu.Lock()
		alice.rig.rt.role = &r
		alice.rig.rt.mu.Unlock()
	}
	role(identity.Role{Listed: true, Devices: 2, Lane: 2})
	if st := alice.app.DeviceState(); st.ReadOnly || st.Banner != "" || st.Primary {
		t.Fatalf("a listed second device: %+v", st)
	}
	role(identity.Role{Devices: 2})
	if st := alice.app.DeviceState(); !st.ReadOnly || st.Banner == "" {
		t.Fatalf("a device the list does not hold: %+v", st)
	}
}

// GUEST-BOOTSTRAP: the role is asked again at the "yes". A device that handed the account over between the scan and the answer
// gives no root, lists nothing and sends nothing.
func TestADeviceThatStoppedBeingPrimaryDoesNotAnswer(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	ch := &linkChan{}
	alice.app.SetLinkChannelForTest(ch)
	asked := 0
	alice.app.SetLinkRootForTest(func() ([]byte, error) { asked++; return []byte("the root of the tree"), nil })
	pending, err := devlink.Begin([]byte("k"), alice.world.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.app.LinkScan(pending.Invitation().String()); err != nil {
		t.Fatal(err)
	}
	alice.rig.rt.mu.Lock()
	alice.rig.rt.role = &identity.Role{Listed: true, Devices: 2}
	alice.rig.rt.mu.Unlock()
	if err := alice.app.LinkConfirm(context.Background(), true, alice.app.LinkCodeForTest(), ""); !errors.Is(err, app.ErrNotPrimaryDevice) {
		t.Fatalf("a device that only reads answered: %v", err)
	}
	alice.rig.rt.mu.Lock()
	linked := len(alice.rig.rt.linked)
	alice.rig.rt.mu.Unlock()
	if asked != 0 || linked != 0 {
		t.Fatalf("the root was asked %d times, %d devices listed", asked, linked)
	}
}

func TestALockedProfileSaysToUnlock(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	alice.app.SetLinkChannelForTest(&linkChan{})
	alice.app.SetLinkRootForTest(func() ([]byte, error) { return nil, fmt.Errorf("%w: identity is locked", app.ErrLinkLocked) })
	pending, err := devlink.Begin([]byte("k"), alice.world.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.app.LinkScan(pending.Invitation().String()); err != nil {
		t.Fatal(err)
	}
	err = alice.app.LinkConfirm(context.Background(), true, alice.app.LinkCodeForTest(), "")
	if err == nil || app.UserMessage(err) != "Разблокируйте профиль" {
		t.Fatalf("a locked profile: %v", err)
	}
	alice.rig.rt.mu.Lock()
	linked := len(alice.rig.rt.linked)
	alice.rig.rt.mu.Unlock()
	if linked != 0 {
		t.Fatalf("%d devices listed with no root", linked)
	}
}

// GUEST-BOOTSTRAP: the package carries the root of the account, so a host with an app password asks it again at the "yes",
// unlocked or not. Without the right one nothing leaves.
func TestWithoutTheRightPasswordNothingIsSent(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	ch := &linkChan{}
	alice.app.SetLinkChannelForTest(ch)
	asked := 0
	alice.app.SetLinkRootForTest(func() ([]byte, error) { asked++; return []byte("the root of the tree"), nil })
	alice.app.SetLinkAuthForTest(func(password string) error {
		if password != "right" {
			return app.ErrLinkPassword
		}
		return nil
	})
	pending, err := devlink.Begin([]byte("k"), alice.world.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.app.LinkScan(pending.Invitation().String()); err != nil {
		t.Fatal(err)
	}
	before := len(ch.m)
	for _, password := range []string{"", "wrong"} {
		err := alice.app.LinkConfirm(context.Background(), true, alice.app.LinkCodeForTest(), password)
		if !errors.Is(err, app.ErrLinkPassword) || app.UserMessage(err) != "Неверный пароль приложения" {
			t.Fatalf("password %q: %v", password, err)
		}
	}
	alice.rig.rt.mu.Lock()
	linked := len(alice.rig.rt.linked)
	alice.rig.rt.mu.Unlock()
	if asked != 0 || linked != 0 || len(ch.m) != before {
		t.Fatalf("without the password: root asked %d times, %d devices listed, %d letters sent", asked, linked, len(ch.m)-before)
	}
	// the linking waits: the person types it again
	if err := alice.app.LinkConfirm(context.Background(), true, alice.app.LinkCodeForTest(), "right"); err != nil {
		t.Fatal(err)
	}
	if asked != 1 || len(ch.m) != before+1 {
		t.Fatalf("with the password: root asked %d times, %d letters sent", asked, len(ch.m)-before)
	}
}

// A "yes" alone hands over nothing (LINK-PHISH-1): the digits of the new device are typed on this one.
func TestWithoutTheTypedCodeNothingIsSent(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	alice := ns[0]
	ch := &linkChan{}
	alice.app.SetLinkChannelForTest(ch)
	asked := 0
	alice.app.SetLinkRootForTest(func() ([]byte, error) { asked++; return []byte("the root of the tree"), nil })
	pending, err := devlink.Begin([]byte("k"), alice.world.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	code, err := alice.app.LinkScan(pending.Invitation().String())
	if err != nil {
		t.Fatal(err)
	}
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	before := len(ch.m)
	for _, typed := range []string{"", wrong, code[:5]} {
		if err := alice.app.LinkConfirm(context.Background(), true, typed, ""); !errors.Is(err, app.ErrLinkCode) {
			t.Fatalf("typed %q: %v", typed, err)
		}
	}
	alice.rig.rt.mu.Lock()
	linked := len(alice.rig.rt.linked)
	alice.rig.rt.mu.Unlock()
	if asked != 0 || linked != 0 || len(ch.m) != before {
		t.Fatalf("without the code: root asked %d times, %d devices listed, %d letters sent", asked, linked, len(ch.m)-before)
	}
	// the linking waits, and the digits may be typed in two groups
	if err := alice.app.LinkConfirm(context.Background(), true, code[:3]+" "+code[3:], ""); err != nil {
		t.Fatal(err)
	}
	if asked != 1 || len(ch.m) != before+1 {
		t.Fatalf("with the code: root asked %d times, %d letters sent", asked, len(ch.m)-before)
	}
}

// The window gets only the text of UserMessage: wrong digits must be told as such.
func TestWrongDigitsAreToldToTheWindow(t *testing.T) {
	if got := app.UserMessage(app.ErrLinkCode); got != "Цифры не совпадают — проверьте код на другом устройстве" {
		t.Fatalf("the window is told %q", got)
	}
}
