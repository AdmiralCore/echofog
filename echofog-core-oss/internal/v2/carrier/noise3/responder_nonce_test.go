package noise3

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"

	"github.com/echofog/echofog-core/internal/v2/carrier/noise3/elligator"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3/packet"
)

// side is one listener with a raw socket that stands for the dialer's address.
type side struct {
	l    *Listener
	conn *net.UDPConn
}

func newSide(t *testing.T, mk MaskKey) side {
	t.Helper()
	l, err := Listen("127.0.0.1:0", ListenerConfig{Keys: []MaskKey{mk}, Profile: noPreludeProfile(t)})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	conn, err := net.DialUDP("udp", nil, l.Addr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return side{l: l, conn: conn}
}

// open sends the Init and returns the flow it made.
func (s side) open(t *testing.T, init []byte) *flow {
	t.Helper()
	if _, err := s.conn.Write(init); err != nil {
		t.Fatal(err)
	}
	return waitFlow(t, s.l, s.conn.LocalAddr().(*net.UDPAddr).AddrPort())
}

// answer makes the flow send one datagram and returns what arrived.
func (s side) answer(t *testing.T, f *flow, inner string) []byte {
	t.Helper()
	if _, err := f.send([]byte(inner), time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = s.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, err := s.conn.Read(buf)
	if err != nil {
		t.Fatalf("no answer: %v", err)
	}
	return buf[:n]
}

// takes sends a datagram and says whether the flow took it as a packet of the dialer.
func (s side) takes(t *testing.T, f *flow, datagram []byte) bool {
	t.Helper()
	if _, err := s.conn.Write(datagram); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if f.isEstablished() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func newDialing(t *testing.T, pub []byte) (*dialConn, *fakePC, []byte) {
	t.Helper()
	pc := newFakePC()
	c := newUnitDialConn(t, systemClock{}, [32]byte(pub), func(context.Context) (net.PacketConn, net.Addr, error) { return pc, flowAddr{id: 3}, nil })
	t.Cleanup(func() { _ = c.Close() })
	if err := c.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.write(make([]byte, 700)); err != nil {
		t.Fatal(err)
	}
	return c, pc, pc.snapshot()[0]
}

func (c *dialConn) isAdopted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.adopted != nil
}

// A flow made again from the same Init (a replay a listener could not recognise) has keys of its own: what the
// dialer sealed for the first flow does not open in it.
func TestARepeatedInitGivesOtherDataKeys(t *testing.T) {
	mk, pub := newMaskKey(t, time.Now())
	c, pc, init := newDialing(t, pub)

	first, second := newSide(t, mk), newSide(t, mk)
	f1, f2 := first.open(t, init), second.open(t, init)
	c.handle(first.answer(t, f1, "flight"), time.Now())
	if !c.isAdopted() {
		t.Fatal("the dialer did not take the answer")
	}
	if _, err := c.write([]byte("finished")); err != nil {
		t.Fatal(err)
	}
	sent := pc.snapshot()
	data := sent[len(sent)-1]

	if second.takes(t, f2, data) {
		t.Fatal("a data packet of one flow opened in another flow made from the same Init")
	}
	if !first.takes(t, f1, data) {
		t.Fatal("the data packet did not open in its own flow")
	}
}

// The nonce travels with every answer until the dialer has spoken. The dialer reads such answers until the
// first one without it, and drops the rest.
func TestAnswersCarryTheNonceUntilTheDialerSpeaks(t *testing.T) {
	mk, pub := newMaskKey(t, time.Now())
	c, pc, init := newDialing(t, pub)
	s := newSide(t, mk)
	f := s.open(t, init)

	one, two, late := s.answer(t, f, "one"), s.answer(t, f, "two"), s.answer(t, f, "ten")
	if len(one) != 16+22+3 || len(two) != 16+22+3 || string(one[:16]) != string(two[:16]) {
		t.Fatalf("answers before the dialer spoke: %d and %d bytes", len(one), len(two))
	}
	c.handle(one, time.Now())
	if _, err := c.write([]byte("finished")); err != nil {
		t.Fatal(err)
	}
	sent := pc.snapshot()
	if !s.takes(t, f, sent[len(sent)-1]) {
		t.Fatal("the listener did not take the data packet")
	}
	short := s.answer(t, f, "six")
	if len(short) != 22+3 {
		t.Fatalf("an answer after the dialer spoke is %d bytes", len(short))
	}
	c.handle(two, time.Now())
	c.handle(short, time.Now())
	c.handle(late, time.Now())

	var got []string
	buf := make([]byte, 64)
	for range 3 {
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		n, _, err := c.ReadFrom(buf)
		if err != nil {
			t.Fatalf("delivered %v, then %v", got, err)
		}
		got = append(got, string(buf[:n]))
	}
	if got[0] != "one" || got[1] != "two" || got[2] != "six" {
		t.Fatalf("delivered %v", got)
	}
	_ = c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if n, _, err := c.ReadFrom(buf); err == nil {
		t.Fatalf("an answer with the nonce was read after one without: %q", buf[:n])
	}
}

// A node of the previous format (data keys from the Init alone, no nonce) and a node of this one do not
// understand each other: the packets are dropped without a flow ever starting to carry data.
func TestThePreviousDataKeysAreNotAccepted(t *testing.T) {
	mk, pub := newMaskKey(t, time.Now())
	c, _, init := newDialing(t, pub)

	u := elligator.Forward(init[:32])
	z, err := curve25519.X25519(mk.Private[:], u)
	if err != nil {
		t.Fatal(err)
	}
	okm, err := hkdf.Key(sha256.New, z, nil, string(packet.Info(pub, u)), 192)
	if err != nil {
		t.Fatal(err)
	}
	kI2R, kR2I := [32]byte(okm[64:96]), [32]byte(okm[96:128])
	hpI2R, hpR2I := [32]byte(okm[128:160]), [32]byte(okm[160:192])

	// An old responder answers a new dialer.
	reply, err := packet.SealData(kR2I, hpR2I, 0, []byte("old flight"), 0)
	if err != nil {
		t.Fatal(err)
	}
	c.handle(reply, time.Now())
	if c.isAdopted() {
		t.Fatal("the dialer took an answer under the previous keys")
	}

	// An old dialer meets a new listener.
	s := newSide(t, mk)
	f := s.open(t, init)
	answer := s.answer(t, f, "new flight")
	if _, _, err := packet.OpenData(kR2I, hpR2I, answer, 0); err == nil {
		t.Fatal("the previous keys open an answer of this format")
	}
	data, err := packet.SealData(kI2R, hpI2R, 0, []byte("old data"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if s.takes(t, f, data) {
		t.Fatal("the listener took a packet under the previous keys")
	}
}
