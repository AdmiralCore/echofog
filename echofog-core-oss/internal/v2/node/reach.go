package node

// A node without a listener is reached through its entry node only, by rendezvous IDs of secrets it
// gave out (docs/protocol/v2/drafts/reach-card.md). This file keeps the secrets other nodes gave to
// this one (the reach store), exchanges them with PASS_GRANT and decides which circuits of the entry
// node this node answers.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	pb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/punch"
	"github.com/echofog/echofog-core/internal/v2/session"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// ReachNamespace is the store namespace of the reach store. Values are encrypted by the store; the
// keys are blinded device IDs.
const ReachNamespace = "v2/reach"

const (
	reachVersion   = 2
	reachRecordLen = 1 + frame.PassGrantSecretLen + 8 + 32 + 32 + 1
	// maxGrantTerm is the longest term a grant may name (one year, plus the clock tolerance of the
	// handshake).
	maxGrantTerm = access.MaxPersonalTTL + objects.ClockSkew*time.Second
	// grantGap: at most one grant per session is taken in this time.
	grantGap = time.Minute
	// maxEarlyGrants bounds the grants held for sessions that are not in the table yet.
	maxEarlyGrants = 64
	// maxShakingPerID bounds the handshakes answered at once on one rendezvous ID. On one invitation
	// a caller holds at most maxCircuitsPerCaller live circuits and all callers together
	// maxCircuitsPerInvite: a link is posted for many people, and none of them may take every slot.
	maxShakingPerID      = 2
	maxCircuitsPerCaller = 2
	maxCircuitsPerInvite = 64
	// linkRegisterWait is how long ReachLink waits for an entry node to take the registration.
	linkRegisterWait = 2 * time.Second
)

// ErrNotReachOnly: the node has a listener of its own.
var ErrNotReachOnly = errors.New("node: the node has a listener of its own")

// ErrLinkNotRegistered: no entry node holds the registration of the contact link yet.
var ErrLinkNotRegistered = errors.New("node: no entry node has taken the contact link yet")

// reachStore maps a device to the secret it gave this node.
type reachStore struct {
	kv  store.KV
	ids *store.IDs
}

type reachEntry struct {
	secret       []byte
	notAfter     time.Time
	node, device [32]byte
	// shared: the secret came with a link, so others hold it too.
	shared bool
}

func (s *reachStore) key(device [32]byte) ([]byte, error) {
	id, err := s.ids.Blind(store.DomainDevice, device[:])
	if err != nil {
		return nil, err
	}
	return append([]byte("d/"), id.Bytes()...), nil
}

func (s *reachStore) put(e reachEntry) error {
	k, err := s.key(e.device)
	if err != nil {
		return err
	}
	v := make([]byte, 0, reachRecordLen)
	v = append(v, reachVersion)
	v = append(v, e.secret...)
	v = binary.BigEndian.AppendUint64(v, uint64(e.notAfter.Unix()))
	v = append(v, e.node[:]...)
	v = append(v, e.device[:]...)
	var flags byte
	if e.shared {
		flags = 1
	}
	v = append(v, flags)
	return s.kv.Put(k, v)
}

func decodeReach(v []byte) (reachEntry, bool) {
	var e reachEntry
	// version 1 had no flags: every secret of it was one a device gave this node
	if len(v) == reachRecordLen-1 && v[0] == 1 {
		v = append(append([]byte{reachVersion}, v[1:]...), 0)
	}
	if len(v) != reachRecordLen || v[0] != reachVersion {
		return e, false
	}
	b := v[1:]
	e.secret, b = append([]byte(nil), b[:frame.PassGrantSecretLen]...), b[frame.PassGrantSecretLen:]
	e.notAfter, b = time.Unix(int64(binary.BigEndian.Uint64(b)), 0), b[8:]
	copy(e.node[:], b)
	copy(e.device[:], b[32:])
	e.shared = b[64]&1 != 0
	return e, true
}

// get returns the live entry of a device.
func (s *reachStore) get(device [32]byte, now time.Time) (reachEntry, bool) {
	k, err := s.key(device)
	if err != nil {
		return reachEntry{}, false
	}
	v, err := s.kv.Get(k)
	if err != nil {
		return reachEntry{}, false
	}
	e, ok := decodeReach(v)
	if !ok || e.device != device {
		return reachEntry{}, false
	}
	if !now.Before(e.notAfter) {
		_ = s.kv.Delete(k)
		return reachEntry{}, false
	}
	return e, true
}

// each calls f for every entry kept.
func (s *reachStore) each(f func(key []byte, e reachEntry)) error {
	var start []byte
	for {
		page, err := s.kv.ScanFrom([]byte("d/"), start, store.MaxScanLimit)
		if err != nil {
			return err
		}
		for _, p := range page {
			if e, ok := decodeReach(p.Value); ok {
				f(p.Key, e)
			}
		}
		if len(page) < store.MaxScanLimit {
			return nil
		}
		start = page[len(page)-1].Key
	}
}

// forgetNode drops every entry of an account.
func (s *reachStore) forgetNode(node [32]byte) error {
	var keys [][]byte
	if err := s.each(func(k []byte, e reachEntry) {
		if e.node == node {
			keys = append(keys, k)
		}
	}); err != nil {
		return err
	}
	var errs []error
	for _, k := range keys {
		errs = append(errs, s.kv.Delete(k))
	}
	return errors.Join(errs...)
}

// reachState is what the runtime keeps about grants.
type reachState struct {
	// meet orders the making and replacing of the meeting secret.
	meet  sync.Mutex
	stale atomic.Pointer[func(NodeID)]

	// grants orders every grant, taken or given, against ForgetReach: none slips in beside the
	// revocation of a contact. It is held before mu and the access manager's lock.
	grants sync.Mutex

	mu     sync.Mutex
	store  *reachStore
	last   map[*mux.Session]time.Time   // the last grant taken on a session
	came   map[[32]byte]time.Time       // when a pass a device had not given before arrived
	early  map[*mux.Session]frame.Frame // a grant that came before its session entered the table
	byLink map[*mux.Session]bool        // sessions the user opened by a contact's link
	cut    map[*mux.Session]bool        // sessions of a forgotten contact, until they end
	space  map[*mux.Session]bool        // sessions opened by what a member of a space published
}

// mark puts a session into one of the per-session sets until the session ends.
func (s *reachState) mark(set map[*mux.Session]bool, sess *mux.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if set[sess] {
		return
	}
	set[sess] = true
	go func() {
		<-sess.Done()
		s.mu.Lock()
		delete(set, sess)
		s.mu.Unlock()
	}()
}

func (s *reachState) marked(set map[*mux.Session]bool, sess *mux.Session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return set[sess]
}

// barred reports an account the user blocked.
func (r *Runtime) barred(node [32]byte) bool { return r.accessMgr.Barred(node) }

func (r *Runtime) openReachStore() error {
	ids, err := store.NewIDs(r.cfg.Account.StorageKey())
	if err != nil {
		return fmt.Errorf("node: reach ids: %w", err)
	}
	r.reach.store = &reachStore{kv: r.cfg.Store.Store(ReachNamespace), ids: ids}
	r.reach.last = map[*mux.Session]time.Time{}
	r.reach.early = map[*mux.Session]frame.Frame{}
	r.reach.byLink = map[*mux.Session]bool{}
	r.reach.cut = map[*mux.Session]bool{}
	r.reach.space = map[*mux.Session]bool{}
	return nil
}

// ReachOnly reports a node without a listener: it is reached through its entry node only.
func (r *Runtime) ReachOnly() bool { return r.accessMgr != nil && r.accessMgr.NoListener() }

// contactAccepted asks the application whether the account is a contact the user keeps.
func (r *Runtime) contactAccepted(node [32]byte) bool {
	f := r.protectFn.Load()
	return f != nil && *f != nil && (*f)(node)
}

// admissionOf is the pass a session of a hidden responder was booked with.
func (r *Runtime) admissionOf(est *session.Established) (admission, bool) {
	r.admitMu.Lock()
	defer r.admitMu.Unlock()
	a, ok := r.admitted[est]
	return a, ok
}

// passSession names the pass of a session of the main identity: the one that admitted it, while it
// is still active, or the one it was opened with. "" means the session has no pass.
func (r *Runtime) passSession(est *session.Established) string {
	if est == nil || est.Session == nil || est.Peer == nil || est.Local.Device != r.cfg.Device || est.Local.Throwaway ||
		r.reach.marked(r.reach.cut, est.Session) {
		return ""
	}
	switch est.Role {
	case session.RoleResponder:
		if r.accessMgr == nil || est.Access == nil {
			return ""
		}
		adm, ok := r.admissionOf(est)
		if !ok {
			return ""
		}
		if _, live := r.accessMgr.LookupPass(adm.pass[:], r.clock.Now()); !live {
			return ""
		}
		if adm.space != "" {
			// many members share a group pass: each has the quota of its own
			return "g/" + adm.pass.String() + "/" + hex.EncodeToString(adm.node[:])
		}
		return "in/" + adm.pass.String()
	case session.RoleInitiator:
		if len(est.Local.AccessSecret) != frame.PassGrantSecretLen {
			return ""
		}
		return "out/" + hex.EncodeToString(handshake.PassID(est.Local.AccessSecret))
	}
	return ""
}

// passKeyOf is passSession by session ID (chat/2, prekeys over a relayed session).
func (r *Runtime) passKeyOf(sid [16]byte) string { return r.passSession(r.sessionBySID(sid)) }

// onPassSession runs once for a session with a pass, before its services are served: the node keeps
// the peer's card and device list, which no DHT has for a node without a listener, and hands the
// peer its pass.
func (r *Runtime) onPassSession(est *session.Established) {
	if r.passSession(est) == "" {
		return
	}
	r.bookPeer(est)
}

// bookPeer puts the verified card of the session's peer and the device list it carries into the
// card book, so the account of a new contact is known without a DHT.
func (r *Runtime) bookPeer(est *session.Established) {
	card, err := objects.VerifyCard(est.Peer.Raw, r.carrierClock.Now())
	if err != nil || card.DeviceID != est.Peer.DeviceID || card.NodeID != est.Peer.NodeID {
		return
	}
	// An invitation card with addresses is not kept: its address and masking key die with the
	// invitation, and it must not stand for the peer card. One without addresses is the way to a
	// node without a listener.
	if card.Scope != objects.ScopeInvite || len(card.Body.GetAddrs()) == 0 {
		if _, err := r.cardBook.Add(card); err != nil {
			r.log.Debug("node: the card of a pass session was not kept", "err", err)
		}
	}
	dl, err := objects.VerifyCarriedDeviceList(card.Body.GetDevices(), r.carrierClock.Now())
	if err != nil || dl.NodeID != card.NodeID {
		return
	}
	if err := r.cardBook.AddDeviceList(dl); err != nil {
		r.log.Debug("node: the device list of a pass session was not kept", "err", err)
	}
}

// sendPassGrant hands the peer of a pass session a secret with which it can reach this node, and
// only this node (drafts/reach-card.md §4): the responder sends the personal pass it booked; the
// initiator, when it has no listener, makes one for the node it opened the session to.
func (r *Runtime) sendPassGrant(ctx context.Context, est *session.Established) {
	if r.accessMgr == nil || !est.Session.HasFeature(frame.FeatureReach) {
		return
	}
	r.reach.grants.Lock()
	defer r.reach.grants.Unlock()
	if r.passSession(est) == "" || r.barred(est.Peer.NodeID) {
		return
	}
	// On a session of a space nothing is given until the user adds the other side as a contact:
	// otherwise a member would keep a way in after being removed from the space
	// (drafts/reach-card.md §4, T11).
	space := r.spaceSession(est)
	if space && !r.contactAccepted(est.Peer.NodeID) {
		return
	}
	var in access.Info
	switch est.Role {
	case session.RoleResponder:
		adm, ok := r.admissionOf(est)
		if !ok {
			return
		}
		if space {
			var err error
			if in, err = r.accessMgr.Grant(ctx, est.Peer.NodeID, est.Peer.DeviceID, false); err != nil {
				r.log.Warn("node: no pass for the peer", "err", err)
				return
			}
		} else if in, ok = r.accessMgr.Pass(adm.pass); !ok {
			return
		}
	case session.RoleInitiator:
		if !r.ReachOnly() {
			return
		}
		var err error
		byLink := r.reach.marked(r.reach.byLink, est.Session)
		if in, err = r.accessMgr.Grant(ctx, est.Peer.NodeID, est.Peer.DeviceID, byLink); err != nil {
			r.log.Warn("node: no pass for the peer", "err", err)
			return
		}
	}
	if in.Kind != access.Personal || in.State != access.Active || len(in.Secret) != frame.PassGrantSecretLen {
		return
	}
	// registered at the entry node before the peer learns of it, as far as the loop is concerned
	r.relayc.kickRegister()
	payload := frame.PassGrant{Secret: in.Secret, NotAfter: uint64(in.AccessExpires.Unix())}.Append(nil)
	if err := est.Session.SendControl(frame.TypePassGrant, frame.FlagIgnorable, payload); err != nil {
		r.log.Debug("node: pass grant was not sent", "err", err)
	}
}

// onPassGrant takes PASS_GRANT from the control stream of a session.
func (r *Runtime) onPassGrant(sess *mux.Session, f frame.Frame) {
	if est := r.estOf(sess); est != nil {
		r.acceptGrant(est, f)
		return
	}
	// The session is not in the table yet (a hidden node books the pass first): hold one grant.
	r.reach.mu.Lock()
	if _, held := r.reach.early[sess]; !held {
		if len(r.reach.early) >= maxEarlyGrants {
			r.reach.mu.Unlock()
			return
		}
		go func() {
			<-sess.Done()
			r.reach.mu.Lock()
			delete(r.reach.early, sess)
			r.reach.mu.Unlock()
		}()
	}
	r.reach.early[sess] = frame.Frame{Type: f.Type, Flags: f.Flags, Payload: append([]byte(nil), f.Payload...)}
	r.reach.mu.Unlock()
	if r.estOf(sess) != nil {
		r.replayGrant(sess)
	}
}

// replayGrant takes the grant held for a session that has entered the table.
func (r *Runtime) replayGrant(sess *mux.Session) {
	r.reach.mu.Lock()
	f, ok := r.reach.early[sess]
	delete(r.reach.early, sess)
	r.reach.mu.Unlock()
	if !ok {
		return
	}
	if est := r.estOf(sess); est != nil {
		r.acceptGrant(est, f)
	}
}

// acceptGrant keeps the secret of a grant under the authenticated device of the session. A grant on
// a session without a pass is ignored, and so is a second one within a minute.
func (r *Runtime) acceptGrant(est *session.Established, f frame.Frame) {
	r.reach.grants.Lock()
	defer r.reach.grants.Unlock()
	if r.reach.store == nil || r.passSession(est) == "" || r.barred(est.Peer.NodeID) {
		return
	}
	if r.spaceSession(est) && !r.contactAccepted(est.Peer.NodeID) {
		return
	}
	g, err := frame.ParsePassGrant(f.Payload)
	if err != nil {
		return
	}
	now := r.clock.Now()
	if g.NotAfter <= uint64(now.Unix()) || g.NotAfter > uint64(now.Add(maxGrantTerm).Unix()) {
		return
	}
	r.reach.mu.Lock()
	if last, ok := r.reach.last[est.Session]; ok && now.Sub(last) < grantGap {
		r.reach.mu.Unlock()
		return
	}
	if _, ok := r.reach.last[est.Session]; !ok {
		sess := est.Session
		go func() {
			<-sess.Done()
			r.reach.mu.Lock()
			delete(r.reach.last, sess)
			r.reach.mu.Unlock()
		}()
	}
	r.reach.last[est.Session] = now
	r.reach.mu.Unlock()
	known := r.reachSecret(est.Peer.DeviceID)
	err = r.reach.store.put(reachEntry{secret: g.Secret, notAfter: time.Unix(int64(g.NotAfter), 0),
		node: est.Peer.NodeID, device: est.Peer.DeviceID})
	if err != nil {
		r.log.Warn("node: the pass of a peer was not kept", "err", err)
		return
	}
	if !bytes.Equal(known, g.Secret) {
		r.reach.passCame(est.Peer.DeviceID, now)
	}
	r.askDirectIfUnknown(est)
}

// passCame notes a new pass, and drops the notes that are no longer fresh.
func (s *reachState) passCame(device [32]byte, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.came == nil {
		s.came = map[[32]byte]time.Time{}
	}
	for d, at := range s.came {
		if now.Sub(at) >= freshPassFor {
			delete(s.came, d)
		}
	}
	s.came[device] = now
}

// freshPass reports whether the device gave this node a new pass within freshPassFor.
func (r *Runtime) freshPass(device [32]byte) bool {
	r.reach.mu.Lock()
	defer r.reach.mu.Unlock()
	at, ok := r.reach.came[device]
	return ok && r.clock.Now().Sub(at) < freshPassFor
}

// reachSecret is the secret the device gave this node, or nil.
func (r *Runtime) reachSecret(device [32]byte) []byte {
	secret, _ := r.reachEntryOf(device)
	return secret
}

// dialSecret is the secret a dial to the device uses, and whether it came from the way of a space
// or is one of a link that others hold too. A pass the device gave this node alone wins; then the
// way a member of a shared space published, which is current while the account is a member; the
// secret of a link, which may be spent or revoked, comes last.
func (r *Runtime) dialSecret(device [32]byte) (secret []byte, space, shared bool) {
	secret, shared = r.reachEntryOf(device)
	if secret != nil && !shared {
		return secret, false, false
	}
	if w := r.spaceWays(); w != nil {
		if s, ok := w.Way(device); ok {
			return s, true, false
		}
	}
	return secret, false, shared
}

// reachEntryOf is the secret of the reach store for a device and whether others hold it too.
func (r *Runtime) reachEntryOf(device [32]byte) ([]byte, bool) {
	if r.reach.store == nil {
		return nil, false
	}
	e, ok := r.reach.store.get(device, r.clock.Now())
	if !ok {
		return nil, false
	}
	return e.secret, e.shared
}

// cutSessions ends every session with the account that a pass admitted or opened, in both
// directions; a session without a pass gives no way back and stays. From the moment it returns they
// count as sessions without a pass.
func (r *Runtime) cutSessions(node [32]byte) {
	if r.table == nil {
		return
	}
	for _, est := range r.table.Sessions() {
		if est == nil || est.Peer == nil || est.Session == nil || est.Peer.NodeID != node ||
			(est.Access == nil && len(est.Local.AccessSecret) == 0) {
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

// OnMeetStale calls f when a contact was not found at its anchor by its meeting secret
// (EventMeetSecretStale); a later call replaces the earlier one.
func (r *Runtime) OnMeetStale(f func(contact NodeID)) { r.reach.stale.Store(&f) }

// ForgetReach ends what a contact and this node can do to reach each other: the pass sessions with
// it end, its entry of the reach store goes and the passes issued to it are revoked
// (drafts/reach-card.md §4).
func (r *Runtime) ForgetReach(ctx context.Context, node NodeID) error {
	r.reach.grants.Lock()
	defer r.reach.grants.Unlock()
	r.cutSessions(node)
	var errs []error
	if r.reach.store != nil {
		errs = append(errs, r.reach.store.forgetNode(node))
	}
	if r.accessMgr != nil {
		if _, err := r.RevokeContactAccess(ctx, node); err != nil && !errors.Is(err, access.ErrNotFound) {
			errs = append(errs, err)
		}
		r.relayc.kickRegister()
	}
	return errors.Join(errs...)
}

// ReachLink returns the standing contact link of a node without a listener. It is handed out only
// when an entry node holds its registration, since nobody could open it before.
func (r *Runtime) ReachLink(ctx context.Context) (string, time.Time, error) {
	if !r.ReachOnly() {
		return "", time.Time{}, ErrNotReachOnly
	}
	in, err := r.accessMgr.StandingInvite(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	return r.heldLink(ctx, in)
}

// heldLink is the link of the invitation once an entry node holds its registration.
func (r *Runtime) heldLink(ctx context.Context, in access.Info) (string, time.Time, error) {
	wait := time.NewTimer(linkRegisterWait)
	defer wait.Stop()
	for {
		changed := r.relayc.registeredChanged()
		if r.relayc.holds(punch.RendezvousID(in.Secret, punch.Day(r.clock.Now()))) {
			return in.Link, in.LinkExpires, nil
		}
		r.relayc.kickRegister()
		select {
		case <-changed:
		case <-wait.C:
			return "", time.Time{}, ErrLinkNotRegistered
		case <-ctx.Done():
			return "", time.Time{}, ctx.Err()
		}
	}
}

// RevokeReachLink revokes the standing contact link. Contacts keep their passes.
func (r *Runtime) RevokeReachLink(ctx context.Context) error {
	if !r.ReachOnly() {
		return ErrNotReachOnly
	}
	err := r.accessMgr.RevokeStanding(ctx)
	r.relayc.kickRegister()
	return err
}

// mayAskAddress says whether a dial through a relay may ask for the address exchange
// (CONNECT{want_addr}).
func (r *Runtime) mayAskAddress(card *objects.Card, secret []byte, link bool) bool {
	// Asking gives ours too: a node without a listener asks accepted contacts only, not a redeemer
	// it answers.
	if r.hidesAddress() && !r.directContact(card.NodeID) {
		return false
	}
	if len(secret) == 0 || card.Scope != objects.ScopeInvite {
		return true
	}
	// A link names an invitation card: whoever posted it must not learn this node's address, nor
	// ours reach them, before the user keeps them as a contact (drafts/reach-card.md §5). The card
	// of the link may still be the newest one of a contact dialed by the pass it gave: that dial is
	// none by the link.
	return !link && r.directContact(card.NodeID)
}

// ownRendezvous finds the pass of this node that a circuit's rendezvous ID belongs to: today's or
// tomorrow's ID, or yesterday's in the first two hours of a day. The entry node keeps an ID until its
// day ends and has no way to remove one, so this check is what makes a revocation take effect
// (drafts/reach-card.md §5).
func ownRendezvous(passes []access.Info, target []byte, now time.Time) (access.Info, bool) {
	if len(target) != 32 {
		return access.Info{}, false
	}
	day := punch.Day(now)
	days := []uint32{day, day + 1}
	if now.UTC().Hour() < 2 {
		days = append(days, day-1)
	}
	for _, in := range passes {
		if in.State != access.Active || len(in.Secret) == 0 {
			continue
		}
		for _, d := range days {
			if punch.RendezvousID(in.Secret, d) == [32]byte(target) {
				return in, true
			}
		}
	}
	return access.Info{}, false
}

// answerable is ownRendezvous over the passes active now and the meeting secret of the account. A
// circuit by the meeting secret has no pass: the result is of no Kind, and the handshake on the
// circuit still admits by a pass.
func (r *Runtime) answerable(target []byte) (access.Info, bool) {
	now := r.clock.Now()
	if in, ok := ownRendezvous(r.accessMgr.Reachable(), target, now); ok {
		return in, true
	}
	meet, err := r.MeetSecret()
	if err != nil || !ownMeeting(meet, target, now) {
		return access.Info{}, false
	}
	return access.Info{State: access.Active, Secret: meet}, true
}

// ownMeeting says whether the target is an ID of the meeting secret that is answered now.
func ownMeeting(secret, target []byte, now time.Time) bool {
	_, ok := ownRendezvous([]access.Info{{State: access.Active, Secret: secret}}, target, now)
	return ok
}

// ---- the meeting secret of the account -------------------------------------------------------------

// MeetSecretTTL is how long a meeting secret lives before the next one replaces it. A contact that
// still has the old one asks for the new one (EventMeetSecretStale).
const MeetSecretTTL = 30 * 24 * time.Hour

var meetKey = []byte("m/secret")

// MeetSecret is the 16-byte meeting secret of this account, which contacts get in an introduction:
// a node without a listener is found at its anchors under the IDs of this secret. It is made on the
// first use and replaced after MeetSecretTTL.
func (r *Runtime) MeetSecret() ([]byte, error) {
	if r.reach.store == nil {
		return nil, ErrClosed
	}
	r.reach.meet.Lock()
	defer r.reach.meet.Unlock()
	return meetSecretIn(r.reach.store.kv, r.clock.Now())
}

// meetSecretIn reads the meeting secret from the store, making a new one when there is none or it
// is older than MeetSecretTTL (or dated that far ahead: the clock was wrong when it was made).
func meetSecretIn(kv store.KV, now time.Time) ([]byte, error) {
	v, err := kv.Get(meetKey)
	switch {
	case err == nil:
		if len(v) == 8+pb.MeetSecretLen {
			age := now.Sub(time.Unix(int64(binary.BigEndian.Uint64(v)), 0))
			if age < MeetSecretTTL && age > -MeetSecretTTL {
				return append([]byte(nil), v[8:]...), nil
			}
		}
	case !errors.Is(err, store.ErrNotFound):
		return nil, fmt.Errorf("node: meeting secret: %w", err)
	}
	v = binary.BigEndian.AppendUint64(nil, uint64(now.Unix()))
	v = append(v, make([]byte, pb.MeetSecretLen)...)
	if _, err := rand.Read(v[8:]); err != nil {
		return nil, fmt.Errorf("node: meeting secret: %w", err)
	}
	if err := kv.Put(meetKey, v); err != nil {
		return nil, fmt.Errorf("node: meeting secret: %w", err)
	}
	return append([]byte(nil), v[8:]...), nil
}

// answersByPassOnly: a hidden or unlisted node with an access manager answers circuits on the
// rendezvous IDs of its passes only.
func (r *Runtime) answersByPassOnly() bool {
	return r.accessMgr != nil && r.Self().Visibility != cards.Visible
}
