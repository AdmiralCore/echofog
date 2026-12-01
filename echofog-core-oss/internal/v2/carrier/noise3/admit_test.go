package noise3

import (
	"context"
	"crypto/rand"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// A punch socket (services.md §6.4) looks at an Init only from an address it was told to
// expect, and is dialed with a masking key that no card holds.
func TestAdmitAndDialByMaskKey(t *testing.T) {
	var key MaskKey
	if _, err := rand.Read(key.Private[:]); err != nil {
		t.Fatal(err)
	}
	pubBytes, err := curve25519.X25519(key.Private[:], curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	var pub [32]byte
	copy(pub[:], pubBytes)

	var admitted atomic.Bool
	var asked atomic.Int64
	l, err := Listen("127.0.0.1:0", ListenerConfig{Keys: []MaskKey{key}, Admit: func(a netip.Addr) bool {
		asked.Add(1)
		return admitted.Load() && a == netip.MustParseAddr("127.0.0.1")
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	from, _, _ := startNoise3(t)
	req := carrier.DialRequest{Addr: &pb.Addr{Suite: objects.SuiteNoise3, Host: "127.0.0.1",
		Port: uint32(l.Addr().(*net.UDPAddr).Port)}}

	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if c, err := from.DialFrom(ctx, DialerConfig{MaskKey: &pub}, req, 24); err == nil {
		_ = c.Close()
		t.Fatal("an address that was not admitted got a carrier")
	}
	if asked.Load() == 0 {
		t.Fatal("the stand is wrong: nothing reached the listener")
	}
	l.mu.Lock()
	flows := len(l.flows)
	l.mu.Unlock()
	if flows != 0 {
		t.Fatalf("%d flows for an address that was not admitted", flows)
	}

	admitted.Store(true)
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	acc := make(chan error, 1)
	go func() { _, err := l.Accept(ctx2); acc <- err }()
	c, err := from.DialFrom(ctx2, DialerConfig{MaskKey: &pub}, req, 24)
	if err != nil {
		t.Fatalf("dial by masking key: %v", err)
	}
	defer c.Close()
	if err := <-acc; err != nil {
		t.Fatalf("accept: %v", err)
	}
}

// A punch dial with a key from the peer's offer needs no card: neither an address in it nor a key.
func TestPunchNetDialsByTheOfferedKey(t *testing.T) {
	var key MaskKey
	if _, err := rand.Read(key.Private[:]); err != nil {
		t.Fatal(err)
	}
	pubBytes, err := curve25519.X25519(key.Private[:], curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Listen("127.0.0.1:0", ListenerConfig{Keys: []MaskKey{key}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	a, _, _ := startNoise3(t)
	var pub [32]byte
	copy(pub[:], pubBytes)
	p := &PunchNet{Listener: a, Mask: &pub}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	acc := make(chan error, 1)
	go func() { _, err := b.Accept(ctx); acc <- err }()
	c, err := p.Dial(ctx, []netip.AddrPort{b.Addr().(*net.UDPAddr).AddrPort()}, 24)
	if err != nil {
		t.Fatalf("dial by the offered key: %v", err)
	}
	defer c.Close()
	if err := <-acc; err != nil {
		t.Fatalf("accept: %v", err)
	}
}
