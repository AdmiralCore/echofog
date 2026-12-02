package punch

import (
	"bytes"
	"context"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

type keyedNet struct {
	*fakeNet
	own []byte
	mu2 sync.Mutex
	got [][]byte
}

func (n *keyedNet) Mask() []byte { return n.own }

func (n *keyedNet) SetPeerMask(m []byte) {
	n.mu2.Lock()
	defer n.mu2.Unlock()
	n.got = append(n.got, append([]byte(nil), m...))
}

func (n *keyedNet) peerMasks() [][]byte {
	n.mu2.Lock()
	defer n.mu2.Unlock()
	return append([][]byte(nil), n.got...)
}

func key(b byte) []byte { return append([]byte{0x02}, bytes.Repeat([]byte{b}, 32)...) }

func keyedRig(t *testing.T, role Role) (*rig, *keyedNet) {
	var kn *keyedNet
	r := newRig(t, role, func(c *Config) {
		kn = &keyedNet{fakeNet: c.Net.(*fakeNet), own: key(1)}
		c.Net = kn
	})
	return r, kn
}

func sentOffer(t *testing.T, r *rig, i int) frame.PunchOffer {
	t.Helper()
	o, err := frame.ParsePunchOffer(r.link.frames(frame.TypePunchOffer)[i].payload)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// The key of the socket goes with its addresses, and the key of the peer's offer reaches the
// network before it dials.
func TestKeyedNetOffersItsKeyAndTakesThePeers(t *testing.T) {
	r, kn := keyedRig(t, Initiator)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	go func() { _ = r.eng.Run(ctx) }()
	nonce := offerNonce(t, r)
	if got := sentOffer(t, r, 0).Mask; !bytes.Equal(got, key(1)) {
		t.Fatalf("the offer carries the key %x", got)
	}
	answer := frame.PunchOffer{Nonce: nonce, Mask: key(9)}
	answer.Addrs = mustOffer(t, "203.0.113.5:61000")
	r.eng.HandleControl(frame.Frame{Type: frame.TypePunchOffer, Payload: answer.Append(nil)})
	advanceUntil(t, r.clk, 10*time.Millisecond, 200, func() bool { return kn.dialCount() > 0 })
	got := kn.peerMasks()
	if len(got) == 0 || !bytes.Equal(got[len(got)-1], key(9)) {
		t.Fatalf("keys of the peer given to the network: %x", got)
	}
}

// The answering end offers its key with its addresses.
func TestKeyedResponderAnswersWithItsKey(t *testing.T) {
	r, kn := keyedRig(t, Responder)
	r.eng.HandleControl(offerFrame(5, "203.0.113.5:61000"))
	if got := sentOffer(t, r, 0); !bytes.Equal(got.Mask, key(1)) || len(got.Addrs) != 1 {
		t.Fatalf("answer %+v", got)
	}
	_ = kn
}

// No address, no key: a refusal and an offer of a node that has none carry neither.
func TestKeyedNetSendsNoKeyWithoutAnAddress(t *testing.T) {
	r, _ := keyedRig(t, Responder)
	r.mu.Lock()
	r.allow = false
	r.mu.Unlock()
	r.eng.HandleControl(offerFrame(6, "203.0.113.5:61000"))
	if got := sentOffer(t, r, 0); len(got.Mask) != 0 || len(got.Addrs) != 0 {
		t.Fatalf("a refusal carries %+v", got)
	}
	r2, _ := keyedRig(t, Responder)
	r2.net.own = nil
	r2.eng.HandleControl(offerFrame(7, "203.0.113.5:61000"))
	if got := sentOffer(t, r2, 0); len(got.Mask) != 0 {
		t.Fatalf("an offer without an address carries a key: %+v", got)
	}
}

// Each side decides at the time of use: what forbids punching between the offers and PUNCH_SYNC
// stops the datagrams.
func TestResponderChecksAgainOnSync(t *testing.T) {
	r := newRig(t, Responder)
	r.eng.HandleControl(offerFrame(8, "203.0.113.5:61000"))
	r.mu.Lock()
	r.allow = false
	r.mu.Unlock()
	r.eng.HandleControl(syncFrame(8))
	for range 60 {
		r.clk.Advance(5 * time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	if got := r.net.junkSnapshot(); len(got) != 0 {
		t.Fatalf("%d datagrams after punching was switched off", len(got))
	}
}

func mustOffer(t *testing.T, addrs ...string) []netip.AddrPort {
	t.Helper()
	var out []netip.AddrPort
	for _, a := range addrs {
		out = append(out, netip.MustParseAddrPort(a))
	}
	return out
}
