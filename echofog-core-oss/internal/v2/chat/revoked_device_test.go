package chat

import (
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Once a contact has the list without a removed device it seals nothing for that device any more, neither a new message
// nor one that was already waiting for it, though the device's prekeys are still to be had.
func TestAContactSealsNothingForARemovedDevice(t *testing.T) {
	w := newWorld(t)
	b, c := w.newPeer(), w.newPeer() // b: the device that will be removed
	stays := w.newSibling(b)
	w.send(c, b, "до отзыва")
	w.tick(c)
	if got := b.texts(); len(got) != 1 {
		t.Fatalf("the device that will be removed was not written to: %v", got)
	}
	w.mu.Lock()
	w.down[b.self.Device], w.down[stays.self.Device] = true, true
	w.mu.Unlock()
	w.send(c, b, "ждало")
	w.tick(c)

	raw, err := b.tw.Account.IssueDeviceList(nil, stays.tw.Device, w.clock.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	if b.dl, err = objects.VerifyDeviceList(raw, w.clock.Now()); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.down = map[[32]byte]bool{}
	w.mail = map[[32]byte][][]byte{}
	w.mu.Unlock()
	c.svc.RetryNow(&b.self.Node)
	w.tick(c)
	w.send(c, b, "после отзыва")
	w.tick(c)
	if got := b.texts(); len(got) != 1 {
		t.Fatalf("the removed device got %v", got)
	}
	// the first one went to every device of the account, the removed one included
	got := stays.texts()
	slices.Sort(got)
	if !slices.Equal(got, []string{"до отзыва", "ждало", "после отзыва"}) {
		t.Fatalf("the device that stays got %v", got)
	}
}
