package app

// The way in through the admission queue of those who may let in (group-invite.md section 1.4): each of
// them writes into the log where the introduction of its queue lies, a link carries up to two of those
// pointers, and a newcomer writes its join message into the queues.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

const (
	// maxInviteQueues bounds q of a link.
	maxInviteQueues = 2
	// admitGrace is how long a join message waits for the way into the queues; a way found later takes
	// what waits for it.
	admitGrace = 3 * time.Second
	// admitTerm bounds the fetch of one way.
	admitTerm = 20 * time.Second
	// admitWait is how long a pass of the spaces waits for the queues of this node: an anchor that
	// answers later gets its pointer into the record of the next pass.
	admitWait = 300 * time.Millisecond
)

// inviteQueue is one entry of q: the account of an admitter (hex), its anchor and token, and the sum of
// what lies there (both base64url).
type inviteQueue struct {
	K string `json:"k"`
	P string `json:"p"`
	H string `json:"h"`
}

func (q inviteQueue) parts() (anchor [32]byte, token [16]byte, sum [8]byte, ok bool) {
	p, err := base64.RawURLEncoding.DecodeString(q.P)
	if err != nil || len(p) != len(anchor)+len(token) {
		return anchor, token, sum, false
	}
	h, err := base64.RawURLEncoding.DecodeString(q.H)
	if err != nil || len(h) != len(sum) {
		return anchor, token, sum, false
	}
	copy(anchor[:], p)
	copy(token[:], p[len(anchor):])
	copy(sum[:], h)
	return anchor, token, sum, true
}

// admitRuntime is the part of *node.Runtime behind the admission queues.
type admitRuntime interface {
	// AdmitPointer opens this node's admission queue of a group and says where its introduction lies.
	AdmitPointer(ctx context.Context, group string) (anchor [32]byte, token [16]byte, sum [8]byte, err error)
	// OfferAdmit fetches the introduction a pointer names, of the account of node ID account.
	OfferAdmit(ctx context.Context, account, anchor [32]byte, token [16]byte, sum [8]byte) error
}

// mayAdmit says whether pub may let a newcomer in: the creator, and who may manage roles.
func (a *App) mayAdmit(c convlog.Conv, pub [32]byte) bool {
	r, ok := a.cfg.Groups.rec(c.Group)
	if !ok {
		return false
	}
	id := types.PeerPubKeyToID(pub)
	for _, m := range a.cfg.Convs.Log().Members(c) {
		if m.Peer == id {
			return [32]byte(r.Genesis.CreatorPub) == pub || m.Role.Perms&convlog.PermManageRoles != 0
		}
	}
	return false
}

// refreshAdmit looks at the admission queues of this node, one look at a time. The anchors are asked
// behind the pass, which waits admitWait at most.
func (a *App) refreshAdmit(ctx context.Context, spaces []convlog.Conv, self [32]byte) {
	rt, ok := a.cfg.Runtime.(admitRuntime)
	if !ok || !a.spc.admitting.CompareAndSwap(false, true) {
		return
	}
	done := make(chan struct{})
	a.spc.admits.Add(1)
	go func() {
		defer a.spc.admits.Done()
		defer close(done)
		defer a.spc.admitting.Store(false)
		a.lookAtAdmits(ctx, rt, spaces, self)
	}()
	wait := time.NewTimer(admitWait)
	defer wait.Stop()
	select {
	case <-done:
	case <-wait.C:
	case <-ctx.Done():
	}
}

// lookAtAdmits makes the queue of this node in every space it may let in to, and closes those of the
// spaces it may not any more.
func (a *App) lookAtAdmits(ctx context.Context, rt admitRuntime, spaces []convlog.Conv, self [32]byte) {
	for _, c := range spaces {
		if ctx.Err() != nil {
			return
		}
		if !a.mayAdmit(c, self) {
			if a.admitFor(c, self) != nil {
				a.closeAdmit(ctx, c.Group)
			}
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, publishTimeout)
		anchor, token, sum, err := rt.AdmitPointer(pctx, c.Group)
		cancel()
		if err != nil {
			chat.Journal(nil, "admission queue not ready", "space", chat.ShortID(c.ID[:]), "err", err)
			continue // what the log holds stays
		}
		if !a.mayAdmit(c, self) { // the right went while the anchor was answering
			cctx, cancel := context.WithTimeout(ctx, publishTimeout)
			a.closeAdmit(cctx, c.Group)
			cancel()
			continue
		}
		if a.setAdmit(c.Group, &convlog.AdmitPointer{Anchor: anchor[:], Token: token[:], Sum: sum[:]}) {
			a.kickSpaces() // a new pointer goes into the record
		}
	}
}

// setAdmit keeps the pointer of a space and says whether it is another one.
func (a *App) setAdmit(group string, p *convlog.AdmitPointer) bool {
	a.spc.mu.Lock()
	defer a.spc.mu.Unlock()
	if a.spc.admit == nil {
		a.spc.admit = map[string]*convlog.AdmitPointer{}
	}
	old, known := a.spc.admit[group]
	a.spc.admit[group] = p
	return !known || !proto.Equal(old, p)
}

func (a *App) closeAdmit(ctx context.Context, group string) {
	a.setAdmit(group, nil)
	if rt, ok := a.cfg.Runtime.(interface {
		CloseAdmit(context.Context, string) error
	}); ok {
		_ = rt.CloseAdmit(ctx, group)
	}
}

// admitFor is the pointer this node's record says: what was found last, and before that what the log
// holds, so that a record written early after a start does not drop it.
func (a *App) admitFor(c convlog.Conv, self [32]byte) *convlog.AdmitPointer {
	a.spc.mu.Lock()
	p, looked := a.spc.admit[c.Group]
	a.spc.mu.Unlock()
	if looked {
		return p
	}
	if cur := a.cfg.Convs.Log().Reaches(c)[self].Admit; cur != nil {
		return &convlog.AdmitPointer{Anchor: cur.Anchor, Token: cur.Token, Sum: cur.Sum}
	}
	return nil
}

func sameAdmit(cur *convlog.ReachAdmit, next *convlog.AdmitPointer) bool {
	if cur == nil || next == nil {
		return cur == nil && next == nil
	}
	return bytes.Equal(cur.Anchor, next.Anchor) && bytes.Equal(cur.Token, next.Token) && bytes.Equal(cur.Sum, next.Sum)
}

// admitQueues is q of a link of this node: the pointer of the creator, then of one other member who may
// let in. The maker is reached by the link itself.
func (a *App) admitQueues(cv Convs, c convlog.Conv, r groupRec) []inviteQueue {
	reaches := cv.Log().Reaches(c)
	if len(reaches) == 0 {
		return nil
	}
	self := a.cfg.Groups.cfg.Pub
	keys := [][32]byte{[32]byte(r.Genesis.CreatorPub)}
	for _, m := range cv.Log().Members(c) {
		if m.Pub != keys[0] && m.Pub != self {
			keys = append(keys, m.Pub)
		}
	}
	var out []inviteQueue
	for _, k := range keys {
		p := reaches[k].Admit
		if p == nil || !a.mayAdmit(c, k) {
			continue
		}
		out = append(out, inviteQueue{K: hex.EncodeToString(k[:]),
			P: base64.RawURLEncoding.EncodeToString(slices.Concat(p.Anchor, p.Token)),
			H: base64.RawURLEncoding.EncodeToString(p.Sum)})
		if len(out) == maxInviteQueues {
			break
		}
	}
	return out
}

// offerQueues fetches the ways into the queues a link carries. It waits admitGrace at most; a way that
// comes later takes the messages that wait.
func (a *App) offerQueues(ctx context.Context, queues []inviteQueue) {
	rt, ok := a.cfg.Runtime.(admitRuntime)
	if !ok || len(queues) == 0 {
		return
	}
	self := a.cfg.Groups.cfg.Pub
	done := make(chan struct{}, len(queues))
	n := 0
	for _, q := range queues {
		k, ok := keyOfHex(q.K)
		anchor, token, sum, whole := q.parts()
		if !ok || !whole || k == self {
			continue
		}
		n++
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), admitTerm)
			defer cancel()
			if err := rt.OfferAdmit(ctx, convsync.NodeOf(k), anchor, token, sum); err != nil {
				chat.Journal(nil, "join: admission queue not reached", "err", err)
			}
			done <- struct{}{}
		}()
	}
	grace := time.NewTimer(admitGrace)
	defer grace.Stop()
	for ; n > 0; n-- {
		select {
		case <-done:
		case <-grace.C:
			return
		case <-ctx.Done():
			return
		}
	}
}
