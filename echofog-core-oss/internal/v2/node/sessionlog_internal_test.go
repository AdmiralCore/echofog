package node

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// The journal names why a path was lost and who ended it, by class: never the error text, which
// may hold an address.
func TestPathLossClasses(t *testing.T) {
	t.Parallel()
	read := func(err error) error { return fmt.Errorf("%w: control stream: %w", mux.ErrPathFailed, err) }
	cases := []struct {
		name      string
		err       error
		class, by string
	}{
		{"silence", fmt.Errorf("%w: %w: no authenticated traffic", mux.ErrPathFailed, mux.ErrPathSilent), "silent", "network"},
		{"abandoned here", mux.ErrPathAbandoned, "abandoned", "local"},
		{"abandoned by the peer", fmt.Errorf("%w (peer code %d)", mux.ErrPathAbandoned, 6), "abandoned", "peer"},
		{"closed by the peer", &mux.CloseError{Code: 1, Reason: "203.0.113.7", Remote: true}, "peer-close", "peer"},
		{"end of stream", read(io.EOF), "carrier-eof", "network"},
		{"reset", read(&net.OpError{Op: "read", Err: os.NewSyscallError("read", syscall.ECONNRESET)}), "carrier-reset", "network"},
		{"carrier timeout", read(os.ErrDeadlineExceeded), "carrier-timeout", "network"},
		{"carrier gone", mux.ErrPathFailed, "carrier-closed", "network"},
		{"anything else", errors.New("write to 203.0.113.7 failed"), "carrier-error", "network"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if class, by := pathLossClass(tc.err); class != tc.class || by != tc.by {
				t.Fatalf("got %s/%s, want %s/%s", class, by, tc.class, tc.by)
			}
		})
	}
}

func TestSessionEndClasses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		err       error
		lastBy    string
		class, by string
	}{
		{"closed here", mux.ErrSessionClosed, "", "closed", "local"},
		{"no path left after silence", mux.ErrNoPath, "network", "no-path", "network"},
		{"no path left after the peer closed", mux.ErrNoPath, "peer", "no-path", "peer"},
		{"peer goaway", &mux.GoAwayError{GoAway: frame.GoAway{Code: 8}, Remote: true}, "", "goaway", "peer"},
		{"our goaway", &mux.GoAwayError{GoAway: frame.GoAway{Code: 8}}, "", "goaway", "local"},
		{"rejected", &mux.RejectError{}, "", "reject", "peer"},
		{"protocol", fmt.Errorf("mux: session ended with GOAWAY{1}: %w", errors.New("bad frame")), "", "error", "local"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if class, by := sessionEndClass(tc.err, tc.lastBy); class != tc.class || by != tc.by {
				t.Fatalf("got %s/%s, want %s/%s", class, by, tc.class, tc.by)
			}
		})
	}
}
