package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/require"
)

// A relayed link is a failed direct one only when a direct one was tried. Where nothing tries, the
// window must not say that it did not work out (CALL-RELAY-1).
func TestV2CallPathReasonTellsTriedFromNeverTried(t *testing.T) {
	relayed := func(id byte, tried bool) app.CallPathMember {
		return app.CallPathMember{Peer: types.PeerID{id}, Link: "relay", DirectTried: tried}
	}
	for _, tc := range []struct {
		name    string
		in      app.CallPath
		reason  string
		members []string
	}{
		{"never tried", app.CallPath{InCall: true, Route: "auto", Members: []app.CallPathMember{relayed(1, false)}},
			"nodirect", []string{"nodirect"}},
		{"tried and failed", app.CallPath{InCall: true, Route: "auto", Members: []app.CallPathMember{relayed(1, true)}},
			"relay", []string{"relay"}},
		// one of them was tried: "not enabled" would be wrong about the call
		{"a group of both", app.CallPath{InCall: true, Route: "auto",
			Members: []app.CallPathMember{relayed(1, false), relayed(2, true)}}, "relay", []string{"nodirect", "relay"}},
		{"the relay is chosen", app.CallPath{InCall: true, Route: "relay", Members: []app.CallPathMember{relayed(1, false)}},
			"settings", []string{"settings"}},
		{"behind a proxy", app.CallPath{InCall: true, Route: "relay", Proxy: true,
			Members: []app.CallPathMember{relayed(1, false)}}, "proxy", []string{"proxy"}},
		{"direct", app.CallPath{InCall: true, Route: "auto",
			Members: []app.CallPathMember{{Peer: types.PeerID{1}, Link: "direct"}}}, "", []string{""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := v2CallPath(tc.in)
			require.Equal(t, tc.reason, got.Reason)
			var reasons []string
			for _, m := range got.Members {
				reasons = append(reasons, m.Reason)
			}
			require.Equal(t, tc.members, reasons)
		})
	}
}
