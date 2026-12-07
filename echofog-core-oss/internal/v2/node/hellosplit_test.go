package node_test

import (
	"sync"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
)

// SURV-7: node.Config.HelloSplit reaches the carrier of a direct dial; off by default. Auto is covered in
// routepolicy (a third world of nodes exceeds the memguard limit, memory memguard-test-node-limit).
func TestDirectDialCarriesHelloSplit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mode rp.HelloSplitMode
		want bool
	}{{rp.HelloSplitOff, false}, {rp.HelloSplitOn, true}} {
		var mu sync.Mutex
		var got []carrier.DialRequest
		hook := func(req carrier.DialRequest) { mu.Lock(); got = append(got, req); mu.Unlock() }
		w := newRouteWorld(t, routeOpts{net: rp.NetWired, bCover: true, hook: hook, helloSplit: tc.mode})
		_, _ = w.open(t, node.DialOpt{})
		mu.Lock()
		if len(got) == 0 {
			mu.Unlock()
			t.Fatalf("mode %d: no dial reached a carrier", tc.mode)
		}
		for _, req := range got {
			if req.SplitHello != tc.want {
				t.Errorf("mode %d: SplitHello = %v, want %v", tc.mode, req.SplitHello, tc.want)
			}
		}
		mu.Unlock()
	}
}
