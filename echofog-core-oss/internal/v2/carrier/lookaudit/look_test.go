// Package lookaudit_test records what each direct carrier puts on the wire first, as a middlebox sees it: how many
// packets, how long, what they start with and how random they look. The peer is a socket that never answers, so
// the numbers are those of the dialer's first flight. The assertions keep the look from changing unnoticed.
package lookaudit_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/carrier/reality2"
	"github.com/echofog/echofog-core/internal/v2/carrier/ws2"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/shape"
)

const (
	samples = 8
	listen  = 1200 * time.Millisecond
)

type packet struct {
	data []byte
	at   time.Duration
}

// record dials a silent socket and returns what arrived.
func record(t *testing.T, network string, dial func(ctx context.Context, port uint32)) []packet {
	t.Helper()
	var mu sync.Mutex
	var got []packet
	start := time.Now()
	add := func(b []byte) {
		mu.Lock()
		got = append(got, packet{data: slices.Clone(b), at: time.Since(start)})
		mu.Unlock()
	}
	var port int
	var stop func()
	switch network {
	case "udp":
		c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		port, stop = c.LocalAddr().(*net.UDPAddr).Port, func() { _ = c.Close() }
		go func() {
			buf := make([]byte, 4096)
			for {
				n, err := c.Read(buf)
				if err != nil {
					return
				}
				add(buf[:n])
			}
		}()
	case "tcp":
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port, stop = l.Addr().(*net.TCPAddr).Port, func() { _ = l.Close() }
		go func() {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			_ = c.SetReadDeadline(time.Now().Add(listen))
			buf := make([]byte, 16384)
			for {
				n, err := c.Read(buf)
				if n > 0 {
					add(buf[:n])
				}
				if err != nil {
					return
				}
			}
		}()
	}
	defer stop()
	ctx, cancel := context.WithTimeout(t.Context(), listen)
	defer cancel()
	dial(ctx, uint32(port))
	<-ctx.Done()
	mu.Lock()
	defer mu.Unlock()
	return got
}

func card(t *testing.T) *objects.Card {
	t.Helper()
	sk, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &objects.Card{Body: &pb.NodeCard{MaskKeys: []*pb.MaskKey{{
		Key:      keys.New(keys.X25519, sk.PublicKey().Bytes()),
		NotAfter: uint64(time.Now().Add(time.Hour).Unix()),
	}}}}
}

func params(t *testing.T, p *pb.SuiteParams) []byte {
	t.Helper()
	b, err := objects.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// look is the summary of the first flights of several dials.
type look struct {
	first    [][]byte // the first packet of each dial
	lengths  []int
	counts   []int
	gaps     []time.Duration
	entropy  float64 // bits per byte over all packets
	popcount float64 // set bits per byte; random data gives 4
	printed  float64 // share of printable ASCII
}

func summarise(flights [][]packet) look {
	var l look
	var hist [256]int
	total, ones, text := 0, 0, 0
	for _, f := range flights {
		l.counts = append(l.counts, len(f))
		for i, p := range f {
			l.lengths = append(l.lengths, len(p.data))
			if i == 0 {
				l.first = append(l.first, p.data)
			} else {
				l.gaps = append(l.gaps, p.at-f[i-1].at)
			}
			for _, b := range p.data {
				hist[b]++
				total++
				ones += bits.OnesCount8(b)
				if b >= 0x20 && b < 0x7f {
					text++
				}
			}
		}
	}
	for _, n := range hist {
		if n > 0 {
			q := float64(n) / float64(total)
			l.entropy -= q * math.Log2(q)
		}
	}
	l.popcount, l.printed = float64(ones)/float64(total), float64(text)/float64(total)
	return l
}

func (l look) report(t *testing.T) {
	t.Helper()
	heads := map[string]int{}
	for _, f := range l.first {
		heads[fmt.Sprintf("%x", f[:min(5, len(f))])]++
	}
	t.Logf("packets per dial %v", l.counts)
	t.Logf("length min %d max %d; distinct %d of %d", slices.Min(l.lengths), slices.Max(l.lengths),
		len(slices.Compact(slices.Sorted(slices.Values(l.lengths)))), len(l.lengths))
	if len(l.gaps) > 0 {
		s := slices.Sorted(slices.Values(l.gaps))
		t.Logf("gaps min %v median %v max %v", s[0].Round(time.Millisecond), s[len(s)/2].Round(time.Millisecond), s[len(s)-1].Round(time.Millisecond))
	}
	t.Logf("entropy %.2f bit/byte, popcount %.2f bit/byte, printable %.0f%%", l.entropy, l.popcount, 100*l.printed)
	t.Logf("first 5 bytes: %d distinct of %d", len(heads), len(l.first))
	for h, n := range heads {
		if n > 1 {
			t.Logf("  %s ×%d", h, n)
		}
	}
}

func flights(t *testing.T, network string, dial func(ctx context.Context, port uint32)) look {
	t.Helper()
	all := make([][]packet, samples)
	var wg sync.WaitGroup
	for i := range all {
		wg.Go(func() { all[i] = record(t, network, dial) })
	}
	wg.Wait()
	for i, f := range all {
		if len(f) == 0 {
			t.Fatalf("dial %d sent nothing", i)
		}
	}
	l := summarise(all)
	l.report(t)
	return l
}

func isQUICv1Initial(b []byte) bool {
	return len(b) >= 1200 && b[0]&0xc0 == 0xc0 && binary.BigEndian.Uint32(b[1:5]) == 1
}

func isTLSClientHello(b []byte) bool {
	return len(b) > 5 && b[0] == 0x16 && b[1] == 0x03 && b[2] == 0x01 && b[5] == 0x01
}

// noise3 has no header: what follows the first datagram of a flow looks like random bytes. The first datagram
// is a decoy of the default profile shaped like a QUIC v1 Initial (wire.md §2.7), which the responder drops.
func TestLookNoise3StartsLikeQUIC(t *testing.T) {
	c := card(t)
	d := noise3.NewDialer(noise3.DialerConfig{})
	l := flights(t, "udp", func(ctx context.Context, port uint32) {
		addr := &pb.Addr{Suite: objects.SuiteNoise3, Host: "127.0.0.1", Port: port, Mask: 1,
			Params: params(t, &pb.SuiteParams{Shape: &pb.ShapeProfile{Id: shape.IDDefaultUDP}})}
		if conn, err := d.Dial(ctx, carrier.DialRequest{Card: c, Addr: addr}); err == nil {
			_ = conn.Close()
		}
	})
	for _, f := range l.first {
		if !isQUICv1Initial(f) || f[0]&0x30 != 0 {
			t.Errorf("first datagram is not shaped like a QUIC v1 Initial: len %d, %x", len(f), f[:5])
		}
	}
	if l.entropy < 7.8 || l.popcount < 3.8 || l.popcount > 4.2 {
		t.Errorf("not random-looking any more: entropy %.2f, popcount %.2f", l.entropy, l.popcount)
	}
}

func TestLookReality2QUICIsAQUICInitial(t *testing.T) {
	c := card(t)
	d := reality2.NewDialer(reality2.DialerConfig{})
	l := flights(t, "udp", func(ctx context.Context, port uint32) {
		addr := &pb.Addr{Suite: objects.SuiteReality2QUIC, Host: "127.0.0.1", Port: port, Mask: 1,
			Params: params(t, &pb.SuiteParams{Sni: "cover.example"})}
		if conn, err := d.Dial(ctx, carrier.DialRequest{Card: c, Addr: addr}); err == nil {
			_ = conn.Close()
		}
	})
	for _, f := range l.first {
		if !isQUICv1Initial(f) {
			t.Errorf("first datagram is not a QUIC v1 Initial of 1200+ bytes: len %d, %x", len(f), f[:5])
		}
	}
}

func TestLookReality2TCPIsATLSClientHello(t *testing.T) {
	c := card(t)
	d := reality2.NewTCPDialer(reality2.TCPDialerConfig{})
	l := flights(t, "tcp", func(ctx context.Context, port uint32) {
		addr := &pb.Addr{Suite: objects.SuiteReality2TCP, Host: "127.0.0.1", Port: port, Mask: 1,
			Params: params(t, &pb.SuiteParams{Sni: "cover.example"})}
		if conn, err := d.Dial(ctx, carrier.DialRequest{Card: c, Addr: addr}); err == nil {
			_ = conn.Close()
		}
	})
	for _, f := range l.first {
		if !isTLSClientHello(f) {
			t.Errorf("first bytes are not a ClientHello: %x", f[:6])
		}
	}
}

func TestLookWS2IsATLSClientHello(t *testing.T) {
	c := card(t)
	d := ws2.NewDialer(ws2.DialerConfig{})
	l := flights(t, "tcp", func(ctx context.Context, port uint32) {
		addr := &pb.Addr{Suite: objects.SuiteWS2, Url: fmt.Sprintf("wss://127.0.0.1:%d/x", port), Mask: 1,
			Params: params(t, &pb.SuiteParams{Sni: "cover.example"})}
		if conn, err := d.Dial(ctx, carrier.DialRequest{Card: c, Addr: addr}); err == nil {
			_ = conn.Close()
		}
	})
	for _, f := range l.first {
		if !isTLSClientHello(f) {
			t.Errorf("first bytes are not a ClientHello: %x", f[:6])
		}
	}
}
