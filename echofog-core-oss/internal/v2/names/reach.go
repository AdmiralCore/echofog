package names

import (
	"strings"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

const maxReach = 16384

// reachOK checks the contact link of a claim (names.md §3): an invitation of that account, with no
// address and no masking key, reached through relays of the server's list only.
func (s *Server) reachOK(reach string, account keys.AKey, now time.Time) bool {
	// the https form names a host of its maker's choosing
	if len(reach) > maxReach || !strings.HasPrefix(reach, "echofog://join?") {
		return false
	}
	l, err := objects.ParseLink(reach)
	if err != nil || l.Secret == nil || l.Intro == nil {
		return false
	}
	card, err := l.Verify(now)
	if err != nil || !account.Equal(keys.AKey(card.Body.GetAccount())) {
		return false
	}
	if len(card.Body.GetAddrs()) != 0 || len(card.Body.GetMaskKeys()) != 0 || card.Body.GetLanMask() != nil {
		return false
	}
	intro, err := chatpb.ParseLinkIntro(l.Intro)
	if err != nil {
		return false
	}
	anchors, err := objects.VerifyAnchors(intro.GetAnchors(), now, 0)
	if err != nil || !account.Equal(anchors.Account) {
		return false
	}
	for _, a := range anchors.List {
		if !s.cfg.IsRelay(a.Node) {
			return false
		}
	}
	queue := intro.GetQueue().GetAnchor()
	if len(queue) != 32 || !s.cfg.IsRelay([32]byte(queue)) {
		return false
	}
	return l.Node == "" || s.cfg.EntryLine(l.Node)
}
