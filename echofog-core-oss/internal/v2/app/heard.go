package app

import (
	"encoding/hex"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// Heard names the contacts (hex node IDs) that have said something to this account: a profile or a message
// of theirs is here. It reads what is kept and asks the network nothing.
func (a *App) Heard() map[string]bool {
	out := map[string]bool{}
	cs, err := a.Contacts()
	if err != nil {
		return out
	}
	for _, c := range cs {
		if _, ok := a.profileOf(c.Node); ok {
			out[c.Node] = true
		}
	}
	cv, err := a.convs()
	if err != nil {
		return out
	}
	metas, err := cv.Log().Conversations()
	if err != nil {
		return out
	}
	for _, m := range metas {
		c, ok := convOfMeta(m)
		if !ok || c.Kind != convlog.KindDM || cv.Log().AuthorSeq(c, c.Peer) == 0 {
			continue
		}
		pub, ok := cv.PubOfPeer(c.Peer)
		if !ok {
			pub, ok = a.savedPub(c.Peer)
		}
		if ok {
			n := convsync.NodeOf(pub)
			out[hex.EncodeToString(n[:])] = true
		}
	}
	return out
}
