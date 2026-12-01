package mux

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// An older peer does not offer feature reach: no PASS_GRANT is sent to it, and one that arrives
// anyway (a newer sender that ignores the negotiation) is skipped, the session stays up.
func TestReachPassGrantWithAnOlderPeer(t *testing.T) {
	var got atomic.Int32
	pr := sessionPair(t, false, func(a, b *Config) {
		b.OnControl = func(uint64, frame.Frame) { got.Add(1) }
	})
	grant := frame.PassGrant{Secret: make([]byte, 16), NotAfter: 1}.Append(nil)
	if err := pr.a.SendControl(frame.TypePassGrant, frame.FlagIgnorable, grant); !errors.Is(err, ErrFeatureNotSelected) {
		t.Fatalf("sent to a peer without the feature: %v", err)
	}
	if err := pr.a.path0Ctrl().WriteFrame(frame.TypePassGrant, frame.FlagIgnorable, grant); err != nil {
		t.Fatal(err)
	}
	if _, err := pr.a.Ping(ctxT(t)); err != nil {
		t.Fatalf("the session ended on an ignorable PASS_GRANT: %v", err)
	}
	if got.Load() != 0 {
		t.Fatal("a frame of a feature that was not negotiated was delivered")
	}
}
