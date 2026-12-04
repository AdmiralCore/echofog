package call

import (
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
)

const adaptiveLayersSwitch = "ECHOFOG_ADAPTIVE_LAYERS"

const oneLayerBackAfter = 30 * time.Second

type oneViewerRule struct{}

func (r *oneViewerRule) step(single, crowd bool, now time.Time) bool { return false }

func watchersOf(subs, children []types.PeerID, self types.PeerID, relayed func(types.PeerID) bool) (single, crowd bool) {
	return false, false
}
