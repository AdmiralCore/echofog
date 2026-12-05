package quicx

import (
	"context"
	"io"
	"math"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apernet/quic-go"
)

// slowConn sends every datagram a little later, in order: a path with a round trip, over which a
// window that is read fast enough grows.
type slowConn struct {
	net.PacketConn
	out  chan slowPacket
	done chan struct{}
}

type slowPacket struct {
	b    []byte
	to   net.Addr
	when time.Time
}

func newSlowConn(t *testing.T) *slowConn {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &slowConn{PacketConn: pc, out: make(chan slowPacket, 1<<14), done: make(chan struct{})}
	go func() {
		for {
			select {
			case p := <-c.out:
				time.Sleep(time.Until(p.when))
				_, _ = pc.WriteTo(p.b, p.to)
			case <-c.done:
				return
			}
		}
	}()
	t.Cleanup(func() { close(c.done); _ = pc.Close() })
	return c
}

func (c *slowConn) WriteTo(b []byte, to net.Addr) (int, error) {
	select {
	case c.out <- slowPacket{append([]byte(nil), b...), to, time.Now().Add(5 * time.Millisecond)}:
	default: // the queue of the path is full: the datagram is lost
	}
	return len(b), nil
}

// windowPair is a connection to a listener whose streams draw on budget: from sends, to receives.
func windowPair(t *testing.T, budget *WindowBudget) (from, to *quic.Conn) {
	t.Helper()
	client, server, err := Noise3TLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	conf := &quic.Config{MaxIncomingStreams: 256}
	BoundStreamWindows(conf, budget)
	l, err := quic.Listen(newSlowConn(t), server, conf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	from, err = quic.Dial(ctx, newSlowConn(t), l.Addr(), client, &quic.Config{})
	if err != nil {
		t.Fatal(err)
	}
	to, err = l.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = from.CloseWithError(0, ""); _ = to.CloseWithError(0, "") })
	return from, to
}

// readStream opens a stream, sends total bytes over it while the far end reads, and leaves both open.
func readStream(t *testing.T, from, to *quic.Conn, total int) (out, in *quic.Stream) {
	t.Helper()
	out, err := from.OpenStream()
	if err != nil {
		t.Fatal(err)
	}
	_ = out.SetWriteDeadline(time.Now().Add(20 * time.Second))
	done := make(chan error, 1)
	go func() {
		_, err := out.Write(make([]byte, total))
		done <- err
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	in, err = to.AcceptStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = in.SetReadDeadline(time.Now().Add(20 * time.Second))
	if n, err := io.ReadFull(in, make([]byte, total)); err != nil {
		t.Fatalf("read %d of %d bytes: %v", n, total, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return out, in
}

// unread is how much of a stream the sender gets rid of once nobody reads it any more.
func unread(out *quic.Stream, wait time.Duration) int {
	_ = out.SetWriteDeadline(time.Now().Add(wait))
	n, _ := out.Write(make([]byte, 4<<20))
	return n
}

func wantFree(t *testing.T, b *WindowBudget, want uint64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for b.Free() != want {
		if time.Now().After(deadline) {
			t.Fatalf("%d bytes of the budget are free, want %d", b.Free(), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A stream that is read grows its window out of the budget, and gives it back when it is done.
func TestAReadStreamGrowsAndGivesBack(t *testing.T) {
	const total = 4 << 20
	b := NewWindowBudget(total)
	from, to := windowPair(t, b)
	out, in := readStream(t, from, to, 8<<20)
	if n := unread(out, time.Second); n < 512<<10 || n > RelayStreamWindowMax+4<<10 {
		t.Fatalf("a stream that was read holds %d bytes unread, want 512 KiB to 1 MiB", n)
	}
	wantFree(t, b, total-(RelayStreamWindowMax-RelayStreamWindow))

	// Both ways end: what was read of it, and the other direction.
	out.CancelWrite(0)
	in.CancelRead(0)
	_ = in.Close()
	out.CancelRead(0)
	wantFree(t, b, total)
}

// A connection that closes gives back what its streams had.
func TestAClosedConnectionGivesItsWindowsBack(t *testing.T) {
	const total = 4 << 20
	b := NewWindowBudget(total)
	from, to := windowPair(t, b)
	readStream(t, from, to, 4<<20)
	if b.Free() == total {
		t.Fatal("a stream that was read took nothing of the budget")
	}
	_ = to.CloseWithError(0, "")
	wantFree(t, b, total)
}

// With nothing left of the budget a stream stays at its first window however it is read; what the
// streams grow by never passes the budget.
func TestStreamsGrowNoFurtherThanTheBudget(t *testing.T) {
	const total = 256 << 10
	b := NewWindowBudget(total)
	held := 0
	for range 4 {
		from, to := windowPair(t, b) // a connection each: what one stream holds does not stall the next
		out, _ := readStream(t, from, to, 2<<20)
		held += unread(out, 500*time.Millisecond)
	}
	if limit := 4*(RelayStreamWindow+4<<10) + total; held > limit {
		t.Fatalf("4 streams hold %d bytes unread, want at most %d", held, limit)
	}
	if b.Free() > total {
		t.Fatalf("%d bytes free of a budget of %d", b.Free(), total)
	}
}

// 2048 streams nobody reads take nothing of the budget: each stays at its first window.
func TestUnreadStreamsStayAtTheirFirstWindow(t *testing.T) {
	const total, conns, perConn = 1 << 20, 8, 256
	b := NewWindowBudget(total)
	var held atomic.Int64
	var wg sync.WaitGroup
	for range conns {
		from, _ := windowPair(t, b)
		for range perConn {
			out, err := from.OpenStream()
			if err != nil {
				t.Fatal(err)
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = out.SetWriteDeadline(time.Now().Add(3 * time.Second))
				n, _ := out.Write(make([]byte, 256<<10))
				held.Add(int64(n))
			}()
		}
	}
	wg.Wait()
	if n, limit := held.Load(), int64(conns*perConn*(RelayStreamWindow+4<<10)); n > limit {
		t.Fatalf("%d streams nobody reads hold %d bytes, want at most %d", conns*perConn, n, limit)
	}
	if b.Free() != total {
		t.Fatalf("streams nobody reads took %d bytes of the budget", total-b.Free())
	}
}

// The budget of a relay is a quarter of the soft memory limit less what the first windows of its
// circuits take, both ways, and never under 64 MiB; without a limit it is 256 MiB.
func TestRelayWindowBudget(t *testing.T) {
	for _, c := range []struct {
		limit    int64
		circuits int
		want     uint64
	}{
		{math.MaxInt64, 2048, 256 << 20},
		{700 << 20, 2048, 64 << 20},
		{4 << 30, 2048, 768 << 20},
		{4 << 30, 200, 999 << 20},
	} {
		if got := RelayWindowBudget(c.limit, c.circuits); got != c.want {
			t.Errorf("limit %d, %d circuits: %d, want %d", c.limit, c.circuits, got, c.want)
		}
	}
}

// One connection has at most RelayGrownStreams streams above their first window, so that it cannot
// take the whole budget; a stream that is done leaves its place to another.
func TestAConnectionGrowsOnlySoManyStreams(t *testing.T) {
	const total, share = 64 << 20, RelayStreamWindowMax - RelayStreamWindow
	b := NewWindowBudget(total)
	from, to := windowPair(t, b)
	type pair struct{ out, in *quic.Stream }
	var grown []pair
	for range RelayGrownStreams {
		out, in := readStream(t, from, to, 3<<20)
		grown = append(grown, pair{out, in})
	}
	full := total - b.Free()
	if full == 0 || full > RelayGrownStreams*share {
		t.Fatalf("%d streams took %d bytes of the budget", RelayGrownStreams, full)
	}
	for range 2 {
		out, _ := readStream(t, from, to, 3<<20)
		if took := total - b.Free(); took != full {
			t.Fatalf("a stream past the limit took %d bytes of the budget", took-full)
		}
		if n := unread(out, 300*time.Millisecond); n > RelayStreamWindow+4<<10 {
			t.Fatalf("a stream past the limit holds %d bytes unread", n)
		}
	}

	first := grown[0]
	first.out.CancelWrite(0)
	first.in.CancelRead(0)
	_ = first.in.Close()
	first.out.CancelRead(0)
	deadline := time.Now().Add(5 * time.Second)
	for total-b.Free() == full {
		if time.Now().After(deadline) {
			t.Fatal("a stream that is done gave nothing back")
		}
		time.Sleep(10 * time.Millisecond)
	}
	before := b.Free()
	readStream(t, from, to, 3<<20)
	if b.Free() >= before {
		t.Fatal("the place of a stream that is done is not taken by another")
	}
}
