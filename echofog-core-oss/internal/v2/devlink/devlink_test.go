package devlink

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"
)

type memChan struct {
	mu sync.Mutex
	m  map[string][]byte
}

func newChan() *memChan { return &memChan{m: map[string][]byte{}} }
func (c *memChan) Put(n string, b []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[n] = append([]byte(nil), b...)
	return nil
}
func (c *memChan) Get(n string) ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.m[n]
	return b, ok, nil
}

var t0 = time.Unix(1_800_000_000, 0)

func pkg() *Package {
	return &Package{Root: []byte("the root of the tree"), Copy: []byte("copy"), List: []byte("list")}
}

func TestLinkSucceedsWhenBothSidesConfirmTheSameCode(t *testing.T) {
	ch := newChan()
	n, err := Begin([]byte("new-device-key"), t0)
	if err != nil {
		t.Fatal(err)
	}
	var reg Registry
	a, err := reg.Scan(n.Invitation().String(), ch, t0.Add(10*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	code, err := n.Poll(ch, t0.Add(11*time.Second))
	if err != nil || code == "" || code != a.Code() || len(code) != 6 {
		t.Fatalf("codes: %q %q %v", code, a.Code(), err)
	}
	if !bytes.Equal(a.Device(), []byte("new-device-key")) {
		t.Fatal("the device in the invitation changed")
	}
	if _, _, err := n.Receive(ch, t0.Add(12*time.Second)); !errors.Is(err, ErrNoMatch) {
		t.Fatalf("the package opened before the person said yes: %v", err)
	}
	if err := a.Send(ch, pkg(), false, t0.Add(12*time.Second)); !errors.Is(err, ErrNoMatch) {
		t.Fatalf("sent without a yes: %v", err)
	}
	if _, ok, _ := ch.Get(chanName("pkg", n.Invitation().Nonce)); ok {
		t.Fatal("a package is on the channel without a yes")
	}
	if err := a.Send(ch, pkg(), true, t0.Add(13*time.Second)); err != nil {
		t.Fatal(err)
	}
	n.Matched(true)
	got, ok, err := n.Receive(ch, t0.Add(14*time.Second))
	if err != nil || !ok || string(got.Root) != "the root of the tree" || string(got.List) != "list" || string(got.Copy) != "copy" {
		t.Fatalf("package: %+v %v %v", got, ok, err)
	}
	if err := a.Send(ch, pkg(), true, t0.Add(15*time.Second)); !errors.Is(err, ErrReplay) {
		t.Fatalf("a second package: %v", err)
	}
}

func TestAnExpiredInvitationIsRefused(t *testing.T) {
	ch := newChan()
	n, _ := Begin([]byte("d"), t0)
	var reg Registry
	if _, err := reg.Scan(n.Invitation().String(), ch, t0.Add(Term+time.Second)); !errors.Is(err, ErrExpired) {
		t.Fatalf("main device took an expired invitation: %v", err)
	}
	if _, err := n.Poll(ch, t0.Add(Term+time.Second)); !errors.Is(err, ErrExpired) {
		t.Fatalf("new device waits past its term: %v", err)
	}
	// an invitation with a term far in the future is not taken either
	far, _ := Begin([]byte("d"), t0.Add(time.Hour))
	if _, err := reg.Scan(far.Invitation().String(), ch, t0); !errors.Is(err, ErrExpired) {
		t.Fatalf("far term: %v", err)
	}
	// the package is not sent after its term
	n2, _ := Begin([]byte("d"), t0)
	a, err := reg.Scan(n2.Invitation().String(), ch, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Send(ch, pkg(), true, t0.Add(3*Term)); !errors.Is(err, ErrExpired) {
		t.Fatalf("late send: %v", err)
	}
}

// A third party answers first with a key of its own: the new device shows its code, the real main device shows another, the
// person sees they differ and says no on either side: no package is ever opened.
func TestAnAnswerFromAnotherKeyShowsAnotherCodeAndNothingOpens(t *testing.T) {
	ch := newChan()
	n, _ := Begin([]byte("d"), t0)
	var evil, real Registry
	// the attacker saw the invitation and answers before the real device
	ea, err := evil.Scan(n.Invitation().String(), ch, t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	code, _ := n.Poll(ch, t0.Add(1500*time.Millisecond)) // the new device takes the first answer
	ra, err := real.Scan(n.Invitation().String(), ch, t0.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := n.Poll(ch, t0.Add(3*time.Second)); again != code {
		t.Fatal("the new device switched to a later answer")
	}
	if code != ea.Code() || code == ra.Code() {
		t.Fatalf("codes: new %s, evil %s, real %s", code, ea.Code(), ra.Code())
	}
	// the real person compares, sees a difference, says no
	if err := ra.Send(ch, pkg(), false, t0.Add(4*time.Second)); !errors.Is(err, ErrNoMatch) {
		t.Fatal(err)
	}
	n.Matched(false)
	// the attacker sends a package anyway: the new device does not open it
	if err := ea.Send(ch, pkg(), true, t0.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := n.Receive(ch, t0.Add(6*time.Second)); !errors.Is(err, ErrNoMatch) {
		t.Fatalf("a refused linking opened a package: %v", err)
	}
}

// A package sealed for another invitation (or tampered with) does not open on this device.
func TestAPackageOfAnotherKeyDoesNotOpen(t *testing.T) {
	ch := newChan()
	n, _ := Begin([]byte("d"), t0)
	var reg Registry
	other, _ := Begin([]byte("d"), t0)
	oa, err := reg.Scan(other.Invitation().String(), ch, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := oa.Send(ch, pkg(), true, t0); err != nil {
		t.Fatal(err)
	}
	a, _ := reg.Scan(n.Invitation().String(), ch, t0)
	n.Poll(ch, t0)
	n.Matched(true)
	_ = a
	// put the package made for the other linking under this one's name
	blob, _, _ := ch.Get(chanName("pkg", other.Invitation().Nonce))
	ch.Put(chanName("pkg", n.Invitation().Nonce), blob)
	if _, _, err := n.Receive(ch, t0.Add(time.Second)); !errors.Is(err, ErrPackage) {
		t.Fatalf("a foreign package opened: %v", err)
	}
	// a flipped byte
	if err := a.Send(ch, pkg(), true, t0); err != nil {
		t.Fatal(err)
	}
	b, _, _ := ch.Get(chanName("pkg", n.Invitation().Nonce))
	b[len(b)-1] ^= 1
	ch.Put(chanName("pkg", n.Invitation().Nonce), b)
	if _, _, err := n.Receive(ch, t0.Add(time.Second)); !errors.Is(err, ErrPackage) {
		t.Fatalf("a damaged package opened: %v", err)
	}
}

func TestAnInvitationWorksOnce(t *testing.T) {
	ch := newChan()
	n, _ := Begin([]byte("d"), t0)
	var reg Registry
	if _, err := reg.Scan(n.Invitation().String(), ch, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Scan(n.Invitation().String(), ch, t0.Add(time.Second)); !errors.Is(err, ErrReplay) {
		t.Fatalf("a nonce taken twice: %v", err)
	}
}

func TestBadInvitationTexts(t *testing.T) {
	for _, s := range []string{"", "echofog://link/1", "echofog://link/1?d=AA&k=AA&n=AA&e=1", "https://x/?d=a", "echofog://link/1?d=&k=&n=&e="} {
		if _, err := ParseInvitation(s); err == nil {
			t.Fatalf("%q was taken", s)
		}
	}
}
