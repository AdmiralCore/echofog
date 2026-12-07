package node

// Members of one space reach each other by what each of them published into the space's log
// (docs/protocol/v2/drafts/reach-card.md §7). The runtime knows no spaces: the application answers
// who is a member and which way leads to a member's device (SpaceWays).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/punch"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// maxSpaceSessions bounds the sessions this node opens to members of spaces: the entry node gives a
// node 16 circuits, counted for both ends (drafts/reach-card.md §7.4).
const maxSpaceSessions = 8

// SpaceWays is what the application knows of the spaces of this account.
type SpaceWays interface {
	// Member says whether the account is a current member of the space.
	Member(space string, account [32]byte) bool
	// Way is the secret of the group pass a member of a shared space published for its device. The
	// member's card is in the card book (LearnReachCard). It is a credential: never log it.
	Way(device [32]byte) (secret []byte, ok bool)
}

// GroupWay is what this node publishes into a space: its invitation card, the secret of its group
// pass, the entry node that holds the registration, and the end of the card.
type GroupWay struct {
	Card     []byte
	Secret   []byte
	Relay    NodeID
	NotAfter uint64
}

// SetSpaceWays gives the runtime what the application knows of the spaces.
func (r *Runtime) SetSpaceWays(w SpaceWays) { r.spaces.Store(&w) }

func (r *Runtime) spaceWays() SpaceWays {
	if w := r.spaces.Load(); w != nil {
		return *w
	}
	return nil
}

// OnSessionUp sets what the application runs when a session of the node starts being served; it
// runs in a goroutine of its own.
func (r *Runtime) OnSessionUp(f func(account NodeID)) { r.sessionUp.Store(&f) }

// HasSession says whether a live session of the main identity with the account is up.
func (r *Runtime) HasSession(account NodeID) bool {
	if r.table == nil {
		return false
	}
	for _, est := range r.table.Sessions() {
		if est == nil || est.Peer == nil || est.Local.Device != r.cfg.Device || est.Peer.NodeID != [32]byte(account) || !liveSession(est) {
			continue
		}
		if _, _, ok := est.Session.Paths(); ok {
			return true
		}
	}
	return false
}

// GroupWay returns the way to this node for a space, once an entry node that binds a rendezvous
// holds its registration: a record published before that would lead nowhere.
func (r *Runtime) GroupWay(ctx context.Context, space string) (GroupWay, error) {
	if !r.ReachOnly() {
		return GroupWay{}, ErrNotReachOnly
	}
	in, err := r.accessMgr.GroupPass(ctx, space)
	if err != nil {
		return GroupWay{}, err
	}
	id := punch.RendezvousID(in.Secret, punch.Day(r.clock.Now()))
	changed := r.relayc.registeredChanged()
	relayNode, ok := r.relayc.holder(id)
	if !ok {
		r.relayc.kickRegister()
		wait := time.After(linkRegisterWait)
	waiting:
		for !ok {
			select {
			case <-changed:
				changed = r.relayc.registeredChanged()
				relayNode, ok = r.relayc.holder(id)
			case <-ctx.Done():
				return GroupWay{}, ctx.Err()
			case <-wait:
				break waiting
			}
		}
	}
	if !ok {
		return GroupWay{}, ErrLinkNotRegistered
	}
	return GroupWay{Card: in.Card, Secret: in.Secret, Relay: relayNode, NotAfter: uint64(in.AccessExpires.Unix())}, nil
}

// LinkWay makes the way to this node that a space invitation link carries: an invitation of its own
// access, with an address-less card, once an entry node holds its registration.
func (r *Runtime) LinkWay(ctx context.Context, uses uint32, ttl time.Duration) ([]byte, []byte, error) {
	if !r.ReachOnly() {
		return nil, nil, ErrNotReachOnly
	}
	if ttl <= 0 || ttl > access.DefaultLinkTTL {
		ttl = access.DefaultLinkTTL
	}
	minted, err := r.accessMgr.Mint(ctx, access.MintOptions{MaxEntries: uses, LinkTTL: ttl, Space: true})
	if err != nil {
		return nil, nil, err
	}
	if err := r.waitRegistered(ctx, minted.Secret); err != nil {
		_, _ = r.accessMgr.Revoke(ctx, minted.PassID)
		return nil, nil, err
	}
	return minted.Card, minted.Secret, nil
}

// RevokeLinkWay ends the way a revoked link carried: nobody comes in to this node by it any more.
func (r *Runtime) RevokeLinkWay(ctx context.Context, secret []byte) {
	if !r.ReachOnly() || len(secret) != 16 {
		return
	}
	var id access.PassID
	copy(id[:], handshake.PassID(secret))
	if _, err := r.accessMgr.Revoke(ctx, id); err != nil && !errors.Is(err, access.ErrNotFound) {
		r.log.Debug("node: a link's way was not revoked", "err", err)
	}
	r.relayc.kickRegister()
}

// waitRegistered waits, at most linkRegisterWait, until an entry node holds the registration of a
// secret: what is handed out before leads nowhere.
func (r *Runtime) waitRegistered(ctx context.Context, secret []byte) error {
	wait := time.NewTimer(linkRegisterWait)
	defer wait.Stop()
	for {
		changed := r.relayc.registeredChanged()
		if r.relayc.holds(punch.RendezvousID(secret, punch.Day(r.clock.Now()))) {
			return nil
		}
		r.relayc.kickRegister()
		select {
		case <-changed:
		case <-wait.C:
			return ErrLinkNotRegistered
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// AddLinkWay keeps the way a link carries to its maker: the card goes into the card book, and a dial
// to its device uses the secret of the link. Everybody the link reached holds that secret, so it is
// dialed as a shared one (CONNECT.expect, a bound relay). A pass the maker gives this node later
// replaces it.
func (r *Runtime) AddLinkWay(envelope, secret []byte, account NodeID) error {
	if _, err := r.LearnReachCard(envelope, secret, account); err != nil {
		return err
	}
	card, err := objects.VerifyCard(envelope, r.clock.Now())
	if err != nil {
		return fmt.Errorf("node: link card: %w", err)
	}
	if r.reach.store == nil {
		return nil
	}
	if cur, ok := r.reach.store.get(card.DeviceID, r.clock.Now()); ok && !cur.shared {
		return nil // the maker gave this node a pass of its own
	}
	return r.reach.store.put(reachEntry{secret: secret, notAfter: time.Unix(int64(card.Env.NotAfter), 0), node: account,
		device: card.DeviceID, shared: true})
}

// HasEntry says whether the node holds a session with an entry node that binds a rendezvous: only
// through one can it be reached by a space.
func (r *Runtime) HasEntry() bool {
	if r.table == nil {
		return false
	}
	for _, est := range r.table.Sessions() {
		if est != nil && est.Peer != nil && est.Role == session.RoleInitiator && est.Peer.Flags&objects.FlagRelay != 0 &&
			liveSession(est) && bindsRendezvous(est.Session) {
			return true
		}
	}
	return false
}

// RotateGroupPass revokes this node's group pass of a space at once; the next GroupWay makes a new
// one (drafts/reach-card.md §7.2).
func (r *Runtime) RotateGroupPass(space string) error {
	if !r.ReachOnly() {
		return ErrNotReachOnly
	}
	err := r.accessMgr.RotateGroup(space)
	r.relayc.kickRegister()
	return err
}

// CloseSpaceSessions ends the sessions an account holds by the group pass of a space: it is not a
// member any more.
func (r *Runtime) CloseSpaceSessions(space string, account NodeID) {
	r.admitMu.Lock()
	var gone []*session.Established
	for est, adm := range r.admitted {
		if adm.space == space && adm.node == account {
			gone = append(gone, est)
			delete(r.admitted, est)
		}
	}
	r.admitMu.Unlock()
	for _, est := range gone {
		if est.Session == nil {
			continue
		}
		r.reach.mark(r.reach.cut, est.Session)
		if r.track() {
			go func(est *session.Established) {
				defer r.wg.Done()
				closeRevoked(est)
			}(est)
		}
	}
}

// LearnReachCard puts the card of a member's reach record into the card book, with the device list it
// carries: no DHT has either. The card must be an invitation card of that account without an
// address, for the pass of secret.
func (r *Runtime) LearnReachCard(envelope, secret []byte, account NodeID) (DeviceID, error) {
	card, err := objects.VerifyCard(envelope, r.clock.Now())
	if err != nil {
		return DeviceID{}, fmt.Errorf("node: reach card: %w", err)
	}
	if card.Scope != objects.ScopeInvite || len(card.Body.GetAddrs()) != 0 || card.NodeID != [32]byte(account) ||
		!bytes.Equal(card.Body.GetInviteId(), handshake.PassID(secret)) {
		return DeviceID{}, errors.New("node: the card is not the reach card of this member")
	}
	r.keepCard(card)
	return DeviceID(card.DeviceID), nil
}

// keepCard adds a verified card and the device list it carries to the card book.
func (r *Runtime) keepCard(card *objects.Card) {
	if _, err := r.cardBook.Add(card); err != nil {
		r.log.Debug("node: a card was not kept", "err", err)
	}
	dl, err := objects.VerifyCarriedDeviceList(card.Body.GetDevices(), r.carrierClock.Now())
	if err != nil || dl.NodeID != card.NodeID {
		return
	}
	if err := r.cardBook.AddDeviceList(dl); err != nil {
		r.log.Debug("node: a device list was not kept", "err", err)
	}
}

// GreetContact is told of an account the user has just added or accepted. On the sessions with it
// that are up it hands over the pass of this node (on a session of a space nothing was given before)
// and asks for the exchange of addresses.
func (r *Runtime) GreetContact(account NodeID) {
	if r.table == nil {
		return
	}
	if r.relayc != nil {
		r.relayc.kickRegister() // a pass that waited for this word is one of a contact now
	}
	for _, est := range r.table.Sessions() {
		if est == nil || est.Peer == nil || est.Peer.NodeID != [32]byte(account) || !liveSession(est) {
			continue
		}
		r.askDirect(est)
		if r.spaceSession(est) && r.track() {
			go func(est *session.Established) {
				defer r.wg.Done()
				r.sendPassGrant(r.ctx, est)
			}(est)
		}
	}
}

// spaceSession says whether the session was admitted by, or opened with, a group pass.
func (r *Runtime) spaceSession(est *session.Established) bool {
	if est.Role == session.RoleResponder {
		adm, ok := r.admissionOf(est)
		return ok && adm.space != ""
	}
	return est.Session != nil && r.reach.marked(r.reach.space, est.Session)
}

// admitSpace books a session admitted by a group pass: only a current member of its space comes in,
// and it makes nobody a contact.
func (r *Runtime) admitSpace(id access.PassID, space string, est *session.Established) (admission, []byte, error) {
	w := r.spaceWays()
	if w == nil || !w.Member(space, est.Peer.NodeID) {
		return admission{}, nil, errors.New("node: a group pass of a space the account is not a member of")
	}
	return admission{pass: id, node: NodeID(est.Peer.NodeID), space: space}, nil, nil
}

// trimSpaceSessions ends the longest idle session this node opened to a member when it holds the
// most it may and is about to open another.
func (r *Runtime) trimSpaceSessions() {
	if r.table == nil {
		return
	}
	var mine []*session.Established
	for _, est := range r.table.Sessions() {
		if est != nil && est.Role == session.RoleInitiator && liveSession(est) && r.reach.marked(r.reach.space, est.Session) {
			mine = append(mine, est)
		}
	}
	if len(mine) < maxSpaceSessions {
		return
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].Session.LastActivity().Before(mine[j].Session.LastActivity()) })
	for _, est := range mine {
		if local, peer := est.Session.StreamCounts(); local+peer != 0 {
			continue
		}
		if r.track() {
			go func(est *session.Established) {
				defer r.wg.Done()
				closeRevoked(est)
			}(est)
		}
		return
	}
}

// markSpace notes that this node opened the session by what a member of a space published.
func (r *Runtime) markSpace(sess *mux.Session) { r.reach.mark(r.reach.space, sess) }

// ForgetNewcomer ends the passes the account got by a space link of this node, and the sessions
// they admitted: it was removed from a space (drafts/reach-card.md §7.2, T11). A contact the user
// accepted keeps its pass.
func (r *Runtime) ForgetNewcomer(account NodeID) {
	if !r.ReachOnly() {
		return
	}
	n, err := r.accessMgr.RevokeNewcomer([32]byte(account))
	if err != nil {
		r.log.Warn("node: the pass of a removed newcomer was not revoked", "err", err)
	}
	if n == 0 {
		return
	}
	r.liveAdmitted()
	r.relayc.kickRegister()
}
