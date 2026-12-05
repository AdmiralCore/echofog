package servernode_test

import (
	"context"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/quicx"
	"github.com/echofog/echofog-core/internal/v2/carrier/reality2"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/servernode"
)

func openServer(t *testing.T, dir string) *servernode.Server {
	t.Helper()
	s, err := servernode.Open(t.Context(), dir, nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s
}

// The budget of a server comes from the soft memory limit it runs under and from the circuits its
// profile lets it carry.
func TestTheWindowBudgetFollowsTheMemoryLimit(t *testing.T) {
	for _, c := range []struct {
		limit int64
		want  uint64
	}{{4 << 30, 999 << 20}, {math.MaxInt64, 256 << 20}} {
		t.Run(fmt.Sprint(c.limit), func(t *testing.T) {
			old := debug.SetMemoryLimit(c.limit)
			t.Cleanup(func() { debug.SetMemoryLimit(old) })
			cfg := servernode.DefaultConfig()
			cfg.Roles = []string{"relay"}
			cfg.Relay = &servernode.RelaySpec{Total: 200}
			cfg.Listen = []servernode.ListenSpec{{Suite: "noise3",
				Bind: fmt.Sprintf("127.0.0.1:%d", freeUDPPort(t)), Advertise: "127.0.0.1"}}
			dir := filepath.Join(t.TempDir(), "node")
			if _, err := servernode.Init(dir, cfg); err != nil {
				t.Fatalf("Init: %v", err)
			}
			src := servernode.ListenerSource(openServer(t, dir), 0).(node.Noise3Listener)
			if src.Windows == nil || src.Windows.Free() != c.want {
				t.Fatalf("the budget under a limit of %d: %v, want %d bytes", c.limit, src.Windows, c.want)
			}
		})
	}
}

// The reality2-quic listener of the cover of a server that relays starts its streams at the window
// of a relay.
func TestTheCoverOfARelayBoundsItsStreams(t *testing.T) {
	dir, _ := coverProfile(t)
	code, out, errs := runCLI(nil, "entry", "--data", dir)
	if code != 0 {
		t.Fatalf("entry: %d %q", code, errs)
	}
	entries, err := bootstrap.Parse(out, time.Now())
	if err != nil {
		t.Fatalf("bootstrap.Parse: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	l, err := servernode.ListenerSource(openServer(t, dir), 0).Listen(ctx)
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
	for _, e := range entries {
		if e.Addr.GetSuite() != objects.SuiteReality2QUIC {
			continue
		}
		c, err := reality2.NewDialer(reality2.DialerConfig{}).Dial(ctx, carrier.DialRequest{Addr: e.Addr,
			Card: &objects.Card{Body: &pb.NodeCard{MaskKeys: []*pb.MaskKey{{Key: e.Mask}}}}})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		t.Cleanup(func() { _ = c.Close() })
		select {
		case sc := <-accepted:
			t.Cleanup(func() { _ = sc.Close() })
		case <-ctx.Done():
			t.Fatal("nothing accepted")
		}
		st, err := c.OpenStream(ctx)
		if err != nil {
			t.Fatalf("OpenStream: %v", err)
		}
		_ = st.SetWriteDeadline(time.Now().Add(time.Second))
		if n, _ := st.Write(make([]byte, 1<<20)); n > quicx.RelayStreamWindow+4<<10 {
			t.Fatalf("%d bytes taken of a stream nobody accepts", n)
		}
		return
	}
	t.Fatal("no reality2-quic entry")
}
