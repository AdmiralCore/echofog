package reality2

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
)

// sniCensor stands for a middlebox that reads the SNI from the first TCP segment of a flow only
// (it does not reassemble): it drops a flow whose first segment holds the whole host name, and
// forwards the rest to the server.
type sniCensor struct {
	addr    string
	blocked atomic.Int64
	passed  atomic.Int64
	segs    atomic.Int64 // the size of the first segment of the last flow
}

func newSNICensor(t *testing.T, server, sni string) *sniCensor {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	c := &sniCensor{addr: ln.Addr().String()}
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer in.Close()
				first := make([]byte, 65535)
				_ = in.SetReadDeadline(time.Now().Add(5 * time.Second))
				n, err := in.Read(first) // one read: the first segment as it arrived
				if err != nil {
					return
				}
				first = first[:n]
				c.segs.Store(int64(n))
				if bytes.Contains(first, []byte(sni)) {
					c.blocked.Add(1)
					return
				}
				c.passed.Add(1)
				_ = in.SetReadDeadline(time.Time{})
				out, err := net.Dial("tcp", server)
				if err != nil {
					return
				}
				defer out.Close()
				_, _ = out.Write(first)
				go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
				_, _ = io.Copy(out, in)
			}()
		}
	}()
	return c
}

func TestSplitHelloPassesASNICensor(t *testing.T) {
	r := newTCPRig(t)
	cen := newSNICensor(t, r.ln.Addr().String(), "cover.example")
	// The token binds to the card address, so the card is dialed as it is and only the socket goes
	// to the censor.
	dial := func(split bool) carrier.DialRequest {
		return carrier.DialRequest{Card: r.card, Addr: r.addr, SplitHello: split,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, cen.addr)
			}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req := dial(false)
	if c, err := NewTCPDialer(TCPDialerConfig{}).Dial(ctx, req); err == nil {
		_ = c.Close()
		t.Fatal("without the option the censor should have blocked the flow")
	}
	if cen.blocked.Load() == 0 {
		t.Fatal("the censor did not see the whole SNI in one segment without the option")
	}

	req = dial(true)
	c, err := NewTCPDialer(TCPDialerConfig{}).Dial(ctx, req)
	if err != nil {
		t.Fatalf("with the option the connection must pass the censor: %v", err)
	}
	_ = c.Close()
	if cen.passed.Load() == 0 {
		t.Fatal("the censor passed nothing")
	}
}

// The option must not break a session on a network without a censor.
func TestSplitHelloOnAPlainPath(t *testing.T) {
	r := newTCPRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, err := NewTCPDialer(TCPDialerConfig{}).Dial(ctx, carrier.DialRequest{Card: r.card, Addr: r.addr, SplitHello: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
}
