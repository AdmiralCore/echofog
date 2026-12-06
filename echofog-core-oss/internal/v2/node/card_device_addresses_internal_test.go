package node

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
)

// The node gives the chat the queue a device of a contact announced.
func TestIntroAddressesKnowTheQueueOfADevice(t *testing.T) {
	d := chat.NewMemMailDirectory()
	peer, dev := [32]byte{1}, [32]byte{2}
	_ = d.Put(chat.MailDeviceKey(peer, dev), chat.MailTarget{Queue: [16]byte{7}, NotAfter: time.Now().Add(time.Hour)})
	var book chat.Addresses = introAddresses{announced: d}
	da, ok := book.(chat.DeviceAddresses)
	if !ok {
		t.Fatal("the node's book knows no devices")
	}
	got, ok := da.AddressesOf(peer, dev)
	if !ok || len(got.Private) != 1 || got.Private[0].Queue != [16]byte{7} {
		t.Fatalf("%v %v", got, ok)
	}
	if _, ok := da.AddressesOf(peer, [32]byte{3}); ok {
		t.Fatal("an address for a device that announced none")
	}
}
