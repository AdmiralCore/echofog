package servernode

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/carrier/quicx"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// takenUnread listens with the first source of a server of the roles, without the node above it,
// and is how much of a stream nobody accepts the sender gets rid of.
func takenUnread(t *testing.T, role string) int {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	bind := pc.LocalAddr().String()
	_ = pc.Close()
	cfg := DefaultConfig()
	cfg.Roles = []string{role}
	cfg.Listen = []ListenSpec{{Suite: "noise3", Bind: bind, Advertise: "127.0.0.1"}}
	dir := filepath.Join(t.TempDir(), "node")
	if _, err := Init(dir, cfg); err != nil {
		t.Fatalf("Init: %v", err)
	}
	var out, errs bytes.Buffer
	if code := Main([]string{"entry", "--data", dir}, os.Getenv, &out, &errs); code != 0 {
		t.Fatalf("entry: %d %s", code, errs.String())
	}
	entries, err := bootstrap.Parse(out.String(), time.Now())
	if err != nil {
		t.Fatalf("bootstrap.Parse: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	s, err := Open(ctx, dir, nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	l, err := s.sources[0].(countingSource).src.Listen(ctx)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	accepted := make(chan io.Closer, 1)
	go func() {
		if c, err := l.Accept(ctx); err == nil {
			accepted <- c
		}
	}()
	c, err := noise3.NewDialer(noise3.DialerConfig{}).Dial(ctx, carrier.DialRequest{Addr: entries[0].Addr,
		Card: &objects.Card{Body: &pb.NodeCard{MaskKeys: []*pb.MaskKey{{Key: entries[0].Mask}}}}})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	select {
	case sc := <-accepted:
		t.Cleanup(func() { _ = sc.Close() })
	case <-ctx.Done():
		t.Fatal(fmt.Errorf("accept: %w", ctx.Err()))
	}
	st, err := c.OpenStream(ctx)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	_ = st.SetWriteDeadline(time.Now().Add(time.Second))
	n, _ := st.Write(make([]byte, 1<<20))
	return n
}

// The listeners of a server that relays start their streams at the window of a relay; those of a
// server that does not keep the defaults of QUIC.
func TestOnlyAServerThatRelaysBoundsItsStreams(t *testing.T) {
	for _, role := range []string{"relay", "mailbox"} {
		t.Run(role, func(t *testing.T) {
			n := takenUnread(t, role)
			if bounded := n <= quicx.RelayStreamWindow+4<<10; bounded != (role == "relay") {
				t.Fatalf("%s: %d bytes taken of an unread stream", role, n)
			}
		})
	}
}
