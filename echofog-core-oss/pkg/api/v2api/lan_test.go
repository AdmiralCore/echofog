package v2api

import (
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/lan"
)

type lanTestHost struct {
	saved                  LANSaved
	here                   []string
	anon, strict, relayVia bool
}

func (h *lanTestHost) nearby() *Nearby {
	return NewNearby(LANHost{
		Saved: func() LANSaved { s := h.saved; s.Networks = slices.Clone(s.Networks); return s },
		Save: func(f func(*string, *[]string)) error {
			f(&h.saved.Mode, &h.saved.Networks)
			return nil
		},
		Anonymous: func() bool { return h.anon },
		Strict:    func() bool { return h.strict },
		RelayOnly: func() bool { return h.relayVia },
		Here:      func() []string { return h.here },
	})
}

func TestAMarkOfATemporaryNetworkIsNotSaved(t *testing.T) {
	h := &lanTestHost{here: []string{TemporaryNetwork + "cafe"}}
	n := h.nearby()
	if err := n.SetNetwork(true); err != nil {
		t.Fatal(err)
	}
	st := n.Status()
	if !n.Own(h.here[0]) || st.Network != "own" || !st.Temporary || len(h.saved.Networks) != 0 {
		t.Fatalf("marked: own %v status %+v saved %v", n.Own(h.here[0]), st, h.saved.Networks)
	}
	// a restart, as after the network was left, forgets it
	if h.nearby().Own(h.here[0]) {
		t.Error("the mark outlived the run")
	}
	if err := n.SetNetwork(false); err != nil || n.Own(h.here[0]) {
		t.Errorf("taken back: %v", err)
	}
}

func TestAMarkOfALastingNetworkIsSaved(t *testing.T) {
	h := &lanTestHost{here: []string{"home"}}
	n := h.nearby()
	if err := n.SetNetwork(true); err != nil {
		t.Fatal(err)
	}
	if st := n.Status(); st.Network != "own" || st.Temporary || !slices.Equal(h.saved.Networks, []string{"home"}) || !h.nearby().Own("home") {
		t.Fatalf("status %+v saved %v", st, h.saved.Networks)
	}
	h.here = []string{"cafe"}
	if st := n.Status(); st.Network != "other" {
		t.Errorf("another network: %+v", st)
	}
	h.here = nil
	if err := n.SetNetwork(true); err == nil {
		t.Error("a network that cannot be told apart was marked")
	}
	if err := n.SetMode("sideways"); err == nil {
		t.Error("an unknown mode was taken")
	}
}

type countingTransport struct {
	ifs    []lan.IfaceInfo
	opened int
}

func (c *countingTransport) Interfaces() ([]lan.IfaceInfo, error) { return c.ifs, nil }
func (c *countingTransport) Open(lan.IfaceInfo) (lan.Conn, error) {
	c.opened++
	return nil, errors.New("counted")
}

type oneFriend struct{ hs []byte }

func (oneFriend) Version() uint64 { return 1 }
func (f oneFriend) Devices() []lan.Device {
	return []lan.Device{{ID: lan.DeviceID{2}, HS: [][]byte{f.hs}, Active: time.Now()}}
}

type ownKey struct{ k *ecdh.PrivateKey }

func (o ownKey) Publics() [][]byte { return [][]byte{o.k.PublicKey().Bytes()} }
func (o ownKey) DH(_, peer []byte) ([]byte, error) {
	p, err := ecdh.X25519().NewPublicKey(peer)
	if err != nil {
		return nil, err
	}
	return o.k.ECDH(p)
}

// auto-lan.md §8: nothing is opened on a network the user did not mark, nor in a mode that locks the switch.
func TestNoSocketOfNearbyContactsWithoutAMark(t *testing.T) {
	mine, _ := ecdh.X25519().GenerateKey(rand.Reader)
	friend, _ := ecdh.X25519().GenerateKey(rand.Reader)
	for name, c := range map[string]struct {
		change func(h *lanTestHost)
		opens  bool
	}{
		"marked":          {func(h *lanTestHost) {}, true},
		"not marked":      {func(h *lanTestHost) { h.saved.Networks = nil }, false},
		"switched off":    {func(h *lanTestHost) { h.saved.Mode = "off" }, false},
		"anonymous":       {func(h *lanTestHost) { h.anon = true }, false},
		"saved anonymous": {func(h *lanTestHost) { h.saved.Anonymous = true }, false},
		"strict":          {func(h *lanTestHost) { h.strict = true }, false},
		"relays only":     {func(h *lanTestHost) { h.relayVia = true }, false},
	} {
		h := &lanTestHost{here: []string{"home"}, saved: LANSaved{Mode: "auto", Networks: []string{"home"}}}
		c.change(h)
		n := h.nearby()
		eng, err := lan.NewEngine(lan.Config{Self: lan.DeviceID{1}, Directory: oneFriend{friend.PublicKey().Bytes()},
			Keys: ownKey{mine}, Env: lan.Env{Now: time.Now, Rand: rand.Reader}, Ports: func() []lan.PortSuite { return nil }})
		if err != nil {
			t.Fatal(err)
		}
		tr := &countingTransport{ifs: []lan.IfaceInfo{{Iface: lan.Iface{Index: 2, Addr: netip.MustParseAddr("192.168.1.5"),
			Prefixes: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")}}, Up: true, NetID: "home"}}}
		m := lan.NewManager(lan.ManagerConfig{Engine: eng, Transport: tr, Settings: n.Settings, Own: n.Own})
		m.Tick()
		if got := tr.opened > 0; got != c.opens {
			t.Errorf("%s: sockets opened %v, want %v", name, got, c.opens)
		}
		m.Close()
		eng.Close()
	}
}
