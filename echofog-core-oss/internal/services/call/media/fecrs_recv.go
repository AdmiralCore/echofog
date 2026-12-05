package media

import (
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
)

type rsReceiver struct{ streams map[sourceKey]bool }

func newRSReceiver() *rsReceiver { return &rsReceiver{} }

func (r *rsReceiver) fragment(p *MediaPacket, now time.Time) []fecRebuilt { return nil }

func (r *rsReceiver) parity(p *MediaPacket, from types.PeerID, now time.Time) ([]fecRebuilt, error) {
	return nil, nil
}

func (r *rsReceiver) gc(now time.Time) {}
