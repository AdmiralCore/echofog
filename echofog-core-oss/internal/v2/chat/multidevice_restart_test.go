package chat

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// deviceBook is the address book of a node, over the introductions its directory holds.
type deviceBook struct{ d func() *KnownDir }

func (b deviceBook) Addresses([32]byte) PeerAddresses { return PeerAddresses{} }

func (b deviceBook) AddressesOf(peer, device [32]byte) (PeerAddresses, bool) {
	got, ok := b.d().IntroducedBy(peer, device)
	if !ok {
		return PeerAddresses{}, false
	}
	t := queue(got.Private.GetQueue()[0])
	return PeerAddresses{Private: []MailTarget{t}}, true
}

// The sender restarts after both devices introduced themselves: a letter written then is in the queue
// of each of them within a minute, with no new announcement from either.
func TestAfterARestartTheQueueOfEveryDeviceIsStillKnown(t *testing.T) {
	// the second introduction is the newer of the two, then the older
	t.Run("newer", func(t *testing.T) { restartWithTwoDevices(t, [2]uint64{5, 6}) })
	t.Run("older", func(t *testing.T) { restartWithTwoDevices(t, [2]uint64{6, 5}) })
}

func restartWithTwoDevices(t *testing.T, seq [2]uint64) {
	w := newWorld(t)
	e := &kenv{w: w, bundleN: map[[32]byte]int{}, live: map[[32]byte]bool{}, books: map[[32]byte]*objects.CardBook{},
		kvs: map[[32]byte]*memKV{}, dirs: map[[32]byte]*KnownDir{}, dhtDown: true}
	m := &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{}, put: map[byte][][]byte{}}
	var self [32]byte
	tune := func(sc *ServiceConfig) {
		self = sc.Self.Node
		sc.Mail, sc.Reach, sc.Dir = m, m, e.dirFor(sc.Self.Node)
		sc.Addresses = deviceBook{func() *KnownDir { return e.dirFor(self) }}
	}
	w.tune = tune
	a := w.newPeer()
	w.tune = nil
	b1 := w.newPeer()
	b2 := w.secondDevice(b1)
	for i, p := range []*peer{b1, b2} {
		in := introOf(t, p, seq[i])
		in.Private.Queue = bytes.Repeat([]byte{byte(i + 1)}, 16)
		if err := e.dirFor(a.self.Node).Offer(b1.self.Node, in); err != nil {
			t.Fatal(err)
		}
	}
	w.down[b1.self.Device], w.down[b2.self.Device] = true, true

	e.restart(a.self.Node)
	w.tune = tune
	a.restart()
	w.tune = nil

	w.send(a, b1, "after the restart")
	for range 6 {
		w.later(a, 10*time.Second)
	}
	if len(m.at(1)) != 1 || len(m.at(2)) != 1 {
		t.Fatalf("within a minute: %d envelopes for the first device, %d for the second", len(m.at(1)), len(m.at(2)))
	}
}
