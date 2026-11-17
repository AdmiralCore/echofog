package ws2

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/shape"
)

// SURV-6b: a real ws2 pair over loopback; the records on the wire follow the browser table in both directions, the
// client's with the WebSocket mask (+4 bytes) and the server's without it.

type tapConn struct {
	net.Conn
	mu       sync.Mutex
	in, out  []byte // read from the peer, written to the peer
	isClient bool
}

func (c *tapConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.mu.Lock()
	c.out = append(c.out, p[:n]...)
	c.mu.Unlock()
	return n, err
}

func (c *tapConn) snapshot() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.out...)
}

type tapListener struct {
	net.Listener
	mu    sync.Mutex
	conns []*tapConn
}

func (l *tapListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	t := &tapConn{Conn: c}
	l.mu.Lock()
	l.conns = append(l.conns, t)
	l.mu.Unlock()
	return t, nil
}

// tlsAppLens lists the lengths of the application data records of a TLS byte stream.
func tlsAppLens(b []byte) (out []int) {
	for len(b) >= 5 {
		n := int(b[3])<<8 | int(b[4])
		if len(b) < 5+n {
			break
		}
		if b[0] == 23 {
			out = append(out, n)
		}
		b = b[5+n:]
	}
	return out
}

// wsPayloads lists the payload lengths of the binary frames the node wrote after its 101 answer (unmasked).
func wsPayloads(b []byte) (out []int) {
	i := bytes.Index(b, []byte("\r\n\r\n"))
	if i < 0 {
		return nil
	}
	b = b[i+4:]
	for len(b) >= 2 {
		n, hdr := int(b[1]&0x7f), 2
		switch n {
		case 126:
			if len(b) < 4 {
				return out
			}
			n, hdr = int(b[2])<<8|int(b[3]), 4
		case 127:
			return out
		}
		if len(b) < hdr+n {
			break
		}
		if b[0]&0x0f == 2 {
			out = append(out, n)
		}
		b = b[hdr+n:]
	}
	return out
}

func share(lens []int, tab []uint16, outer func(int) int) (hit, total int) {
	in := map[int]bool{}
	for _, v := range tab {
		in[int(v)] = true
	}
	for _, l := range lens {
		o := outer(l)
		if o < 60 || o > 1000 {
			continue // under the framing's floor, or a record the WebSocket writer may have split
		}
		total++
		if in[o] {
			hit++
		}
	}
	return
}

func TestRealWS2PairWritesBrowserTableRecordsBothWays(t *testing.T) {
	tl := &tapListener{}
	backendWrap = func(l net.Listener) net.Listener { tl.Listener = l; return tl }
	defer func() { backendWrap = nil }()
	r := newRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var client *tapConn
	var cmu sync.Mutex
	accepted := make(chan struct{})
	var sc mux.Carrier
	go func() {
		s, err := r.node.Accept(ctx)
		if err != nil {
			return
		}
		sc = s
		close(accepted)
		ss, err := s.AcceptStream(ctx)
		if err != nil {
			return
		}
		buf := make([]byte, 64)
		for {
			n, err := ss.Read(buf)
			if err != nil {
				return
			}
			_, _ = ss.Write(buf[:n])
		}
	}()
	params, err := objects.Marshal(&pb.SuiteParams{Sni: "cover.example", Shape: &pb.ShapeProfile{Id: shape.IDDefaultTLS}})
	if err != nil {
		t.Fatal(err)
	}
	// a card that names default-tls, as a real node's card does (servernode suiteShape)
	addr := &pb.Addr{Suite: r.addr.Suite, Url: r.addr.Url, Mask: r.addr.Mask, Params: params}
	c, err := r.dialer().Dial(ctx, carrier.DialRequest{Card: r.card, Addr: addr,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			raw, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			cmu.Lock()
			client = &tapConn{Conn: raw, isClient: true}
			cmu.Unlock()
			return client, nil
		}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	<-accepted
	defer sc.Close()
	cs, err := c.OpenStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	msg, reply := make([]byte, 40), make([]byte, 40)
	for i := 0; i < 80; i++ {
		if _, err := cs.Write(msg); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(cs, reply); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Millisecond)
	}
	prof, _ := shape.Builtin(shape.IDDefaultTLS)

	// the client: outer TLS records of the CDN link; a record is a masked WebSocket message of an inner record
	cmu.Lock()
	up := tlsAppLens(client.snapshot())
	cmu.Unlock()
	if len(up) > 4 {
		up = up[4:] // the upgrade request and the inner handshake
	}
	hit, total := share(up, prof.Records.Up, func(l int) int { return l })
	if total < 20 || float64(hit)/float64(total) < 0.6 {
		t.Fatalf("client: %d of %d records on the wire have a length of the table (the mask counts 4 bytes)", hit, total)
	}

	// the server: what the node writes to the CDN's proxy are WebSocket messages (no mask, no outer TLS record)
	tl.mu.Lock()
	var pay []int
	for _, c := range tl.conns {
		if p := wsPayloads(c.snapshot()); len(p) > len(pay) {
			pay = p
		}
	}
	tl.mu.Unlock()
	if len(pay) > 4 {
		pay = pay[4:]
	}
	srvc := &conn{}
	hit, total = share(pay, prof.Records.Down, srvc.OuterRecordLen)
	if total < 20 || float64(hit)/float64(total) < 0.6 {
		t.Fatalf("server: %d of %d messages have an outer length of the table", hit, total)
	}
}
