package chat

import (
	"context"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A session whose two ends disagree (a profile restored from an older copy, an installation made anew) cannot be told
// from an envelope alone: anybody can seal one that names a contact (ЧМ-1). The direct session a DELIVER arrives on
// does say who is there. When three different letters from a contact that is there itself fail to open within
// failWindow, this node starts the session anew, at most once in failWindow per account (services.md 4.4). The contact
// takes the new handshake and makes again, under the same IDs, what it still has in its outbox.

const (
	desyncLetters = 3
	// maxDesync bounds the accounts whose failures are remembered.
	maxDesync = 1024
)

type peerKey2 struct{}

type sessionPeer struct{ node, device [32]byte }

// WithSessionPeer says who the authenticated session is that a DELIVER came on.
func WithSessionPeer(ctx context.Context, node, device [32]byte) context.Context {
	return context.WithValue(ctx, peerKey2{}, sessionPeer{node, device})
}

type desync struct {
	ids     map[[16]byte]time.Time
	renewed time.Time
}

// noteDesync takes a letter that did not open and starts the session anew when that is due. Only a letter that came
// on a session of the very account and device it names counts.
func (s *Service) noteDesync(ctx context.Context, node, device [32]byte, id [16]byte) {
	p, ok := ctx.Value(peerKey2{}).(sessionPeer)
	if !ok || p.node != node || p.device != device {
		return
	}
	if s.cfg.Renews == nil || !s.cfg.Renews(node) {
		return
	}
	now := s.cfg.Now()
	s.mu.Lock()
	d := s.desync[node]
	if d == nil {
		if len(s.desync) >= maxDesync {
			for k := range s.desync {
				delete(s.desync, k)
				break
			}
		}
		d = &desync{ids: map[[16]byte]time.Time{}}
		s.desync[node] = d
	}
	for k, at := range d.ids {
		if now.Sub(at) >= failWindow {
			delete(d.ids, k)
		}
	}
	if len(d.ids) < desyncLetters {
		d.ids[id] = now
	}
	due := len(d.ids) >= desyncLetters && (d.renewed.IsZero() || now.Sub(d.renewed) >= failWindow)
	if due {
		d.renewed = now
		d.ids = map[[16]byte]time.Time{}
	}
	s.mu.Unlock()
	if !due {
		return
	}
	s.invalidate(node) // what waits here was made for the session that is no good
	_, _ = s.enqueue(node, &chatpb.PersonalMessageProto{Control: &chatpb.Control{Kind: &chatpb.Control_Reset_{Reset_: &chatpb.Reset{}}}}, true)
}

// Contact says whether the account is a contact, as the host tells it.
func (s *Service) Contact(node [32]byte) bool { return false }
