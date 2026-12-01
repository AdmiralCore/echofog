package callnet

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// REG-PATH-1: "the path changed" follows the path the call's media takes, which the call's route
// picks, not whichever the session sends everything else on.
type bothLink struct{ tellingLink }

func (bothLink) PathKinds() map[mux.PathKind]int {
	return map[mux.PathKind]int{mux.PathDirect: 1, mux.PathRelay: 1}
}

func TestActivePathIsTheOneTheMediaTakes(t *testing.T) {
	relayActive := tellingLink{mux.LinkInfo{PathID: 3, Kind: mux.PathRelay}}
	tr := New(Config{Links: oneAnyLink{bothLink{relayActive}}})
	if id, kind, ok := tr.ActivePath(types.PeerID{1}); !ok || kind != "direct" || id != 0 {
		t.Fatalf("media goes direct, told %d %q %v", id, kind, ok)
	}
	directActive := tellingLink{mux.LinkInfo{PathID: 5, Kind: mux.PathDirect}}
	tr = New(Config{Links: oneAnyLink{bothLink{directActive}}})
	if id, kind, ok := tr.ActivePath(types.PeerID{1}); !ok || kind != "direct" || id != 5 {
		t.Fatalf("media on the active path, told %d %q %v", id, kind, ok)
	}
}

type oneAnyLink struct{ l route.Link }

func (o oneAnyLink) Link([32]byte) (route.Link, bool) { return o.l, true }
