package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// joinMsg is what a newcomer sends the maker of an invitation.
type joinMsg struct {
	V     int    `json:"v"`
	Group string `json:"g"`
	Nonce string `json:"n"`
	Pub   string `json:"p"`
}

// JoinGroup joins a group by an invitation link. The link is checked here (form, signature, term:
// ErrInvite, one error for all); the group's members decide the rest and say nothing back when they
// refuse, so a revoked invitation and one used up look the same to the newcomer: the group is listed
// as pending and nothing comes (AD20). A ban gets one refusal without detail (JOIN-REFUSE-NAMED-1).
func (a *App) JoinGroup(ctx context.Context, link string) (GroupInfo, error) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return GroupInfo{}, err
	}
	p, err := b.parseInvite(link)
	if err != nil {
		return GroupInfo{}, err
	}
	if p.Exp <= a.cfg.Clock.Now().Unix() {
		return GroupInfo{}, ErrInviteExpired
	}
	// the way to the maker, before anything is sent to it
	if err := a.useInviteWay(p); err != nil {
		return GroupInfo{}, err
	}
	id := p.Genesis.GroupID
	c := convlog.Group(id)
	if old, ok := b.rec(id); ok && cv.Log().Participant(c, cv.Log().Self()) {
		return a.info(cv, c, old), nil
	}
	rec := groupRec{Genesis: p.Genesis, Joined: a.cfg.Clock.Now().UnixMilli(), Via: p.Nonce, Issuer: p.Issuer, Until: p.Exp, Approval: p.Approval, Queues: p.Q}
	if old, ok := b.rec(id); ok && old.Via == p.Nonce {
		rec.Asks = old.Asks // the same link again: its message may still wait to go
	}
	if err := b.put(rec); err != nil {
		return GroupInfo{}, err
	}
	if err := cv.Log().Open(c); err != nil {
		return GroupInfo{}, err
	}
	if _, known := cv.Log().InviteOf(c, p.Nonce); !p.Approval && cv.Log().HasRoster(c) && known && a.joinNow(ctx, b, cv, c) {
		// the history and the invitation are here already (we were in before): the join is written
		// now, the members weigh it
	} else {
		// not written here: our copy may still hold a ban whose lifting never reached us (the banned
		// get no members' events), so the maker decides, and holds the lifted ban
		a.noteJoinAsked(id)
		a.askToJoin(ctx, rec)
		a.planEarlyAsks(id)
	}
	if bannedHere(cv, c) && !a.waitLetBack(ctx, cv, c) {
		return GroupInfo{}, ErrRemovedHere
	}
	rec, _ = b.rec(id)
	return a.info(cv, c, rec), nil
}

// joinNow writes our own join event, once per invitation we took, and sends it to the members. It
// reports whether the join was written: a refusal (our copy holds a ban) is silent here and leaves
// the join unclaimed, so that the maker can be asked instead.
func (a *App) joinNow(ctx context.Context, b *GroupBook, cv Convs, c convlog.Conv) bool {
	if cv.Log().Closed(c) {
		return false
	}
	r, ok := b.claimJoin(c.Group)
	if !ok {
		return false
	}
	raw, err := a.memberEvent(cv, c, &convlog.MemberBody{Action: convlog.MemberJoin, Member: a.selfPubBytes(), Via: r.Via})
	if err != nil {
		b.unclaimJoin(c.Group)
		return false
	}
	a.publishGroup(ctx, cv, c, raw)
	a.publishProfile(ctx, c.Group) // our own name, in the space we have just come into
	// our own list may not name the one who let us in (we were removed once): they get it directly
	if p, ok := keyOfHex(r.Issuer); ok {
		a.sendEvent(ctx, p, raw)
	}
	return true
}

// hello opens a sync with a peer when the engine can.
func (a *App) hello(ctx context.Context, cv Convs, pub [32]byte) {
	if h, ok := cv.(interface {
		Hello(context.Context, [32]byte) error
	}); ok {
		_ = h.Hello(ctx, pub)
	}
}

// handOver sends a newcomer what the group's log holds, so that it knows who is in and what they may do.
func (a *App) handOver(ctx context.Context, cv Convs, c convlog.Conv, pub [32]byte) {
	if a.cfg.Chat == nil {
		return
	}
	for _, raw := range a.history(cv, c) {
		a.sendEvent(ctx, pub, raw)
	}
	a.hello(ctx, cv, pub)
}

// handHistory is the history of a group as it was read for a newcomer.
type handHistory struct {
	raws [][]byte
	kept int // the events the log held then
	at   time.Time
}

// history is what a newcomer is handed of the group's log. Those who come together share it: it is read again when the log
// holds another number of events, and after historyFor. What one of them misses, the sync brings.
func (a *App) history(cv Convs, c convlog.Conv) [][]byte {
	kept, now := cv.Log().Kept(c), a.cfg.Clock.Now()
	a.hmu.Lock()
	h, ok := a.handHist[c.Group]
	a.hmu.Unlock()
	if ok && h.kept == kept && now.Sub(h.at) < historyFor {
		return h.raws
	}
	h = handHistory{raws: cv.Log().Export(c, handOverBytes), kept: kept, at: now}
	a.hmu.Lock()
	defer a.hmu.Unlock()
	if a.handHist == nil {
		a.handHist = map[string]handHistory{}
	}
	a.handHist[c.Group] = h
	a.handRead++
	return h.raws
}

// dropOldHistoriesLocked lets go of the histories nobody will be handed any more. a.hmu is held.
func (a *App) dropOldHistoriesLocked(now time.Time) {
	for g, h := range a.handHist {
		if now.Sub(h.at) >= historyFor {
			delete(a.handHist, g)
		}
	}
}

// joinAllowed says whether the newcomer pub may still be answered on the word of m: the group is here
// and open, the invitation holds and the newcomer is not banned.
func (a *App) joinAllowed(m joinMsg, pub [32]byte) (Convs, convlog.Conv, convlog.Invite, bool) {
	cv, c, inv, ok, banned := a.joinCheck(m, pub)
	return cv, c, inv, ok && !banned
}

// joinCheck is joinAllowed that tells a ban apart: ok says the group is here and open and the invitation
// holds, banned that the newcomer is banned. Only a request that is right in everything but the ban may be refused.
func (a *App) joinCheck(m joinMsg, pub [32]byte) (cv Convs, c convlog.Conv, inv convlog.Invite, ok, banned bool) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return nil, c, inv, false, false
	}
	if _, ok := b.rec(m.Group); !ok {
		return nil, c, inv, false, false
	}
	c = convlog.Group(m.Group)
	l := cv.Log()
	if l.Open(c) != nil || !l.Participant(c, l.Self()) || l.Closed(c) {
		return nil, c, inv, false, false // a closed group lets nobody in and hands nothing over
	}
	inv, ok = l.InviteOf(c, m.Nonce)
	if !ok || inv.Spent() || inv.Exp <= a.cfg.Clock.Now().Unix() {
		return nil, c, inv, false, false
	}
	peer := types.PeerPubKeyToID(pub)
	for _, x := range l.Banned(c) {
		if x.Peer == peer {
			return cv, c, inv, true, true
		}
	}
	return cv, c, inv, true, false
}

// refuseMsg is the refusal of an admission: it names the invitation it answers and nothing else, no
// word of a ban or of who decided.
type refuseMsg struct {
	V     int    `json:"v"`
	Group string `json:"g"`
	Nonce string `json:"n"`
}

// refusals is what one key was refused for one group in the window that began at from.
type refusals struct {
	from, last time.Time
	n          int
}

// refuseJoin tells a banned newcomer that it is not let in, within the limit of refuseMost.
func (a *App) refuseJoin(ctx context.Context, m joinMsg, pub [32]byte) {
	if a.cfg.Chat == nil {
		return
	}
	now := a.cfg.Clock.Now()
	key := m.Group + "/" + hex.EncodeToString(pub[:])
	a.hmu.Lock()
	r, ok := a.refused[key]
	if !ok || now.Sub(r.from) >= refuseEvery {
		r = refusals{from: now}
	} else if r.n >= refuseMost || now.Sub(r.last) < refuseGap {
		a.hmu.Unlock()
		return
	}
	if a.refused == nil || len(a.refused) >= maxHanded {
		for k, x := range a.refused {
			if now.Sub(x.from) >= refuseEvery {
				delete(a.refused, k)
			}
		}
		if a.refused == nil || len(a.refused) >= maxHanded {
			a.refused = map[string]refusals{}
		}
	}
	r.last, r.n = now, r.n+1
	a.refused[key] = r
	a.hmu.Unlock()
	raw, err := json.Marshal(refuseMsg{V: 1, Group: m.Group, Nonce: m.Nonce})
	if err != nil {
		return
	}
	_, _ = a.cfg.Chat.Send(ctx, convsync.NodeOf(pub), &chatpb.PersonalMessageProto{Metadata: refusePrefix + string(raw)})
}

// forgetRefusals drops the count of the refusals that went to a key: after its ban is lifted, a new one
// is answered from the beginning.
func (a *App) forgetRefusals(group string, pub [32]byte) {
	a.hmu.Lock()
	defer a.hmu.Unlock()
	delete(a.refused, group+"/"+hex.EncodeToString(pub[:]))
}

// onRefusal takes the refusal of an admission. It counts only when it comes from the maker of the
// invitation or, for a link with approval, from another the join message went to; it names the
// invitation we hold and we are not in: then the wait is over.
func (a *App) onRefusal(from [32]byte, md string) {
	b, cv, err := a.groupEnv()
	if err != nil || len(md) > maxJoinMsg {
		return
	}
	var m refuseMsg
	if json.Unmarshal([]byte(md[len(refusePrefix):]), &m) != nil || m.V != 1 {
		return
	}
	r, ok := b.rec(m.Group)
	if !ok || r.pendingUntil() == 0 || r.Via != m.Nonce {
		return
	}
	asked := false
	if issuer, ok := keyOfHex(r.Issuer); ok && convsync.NodeOf(issuer) == from {
		asked = true
	}
	if r.Approval {
		if creator := [32]byte(r.Genesis.CreatorPub); convsync.NodeOf(creator) == from {
			asked = true
		}
		for _, q := range r.Queues {
			if k, ok := keyOfHex(q.K); ok && convsync.NodeOf(k) == from {
				asked = true
			}
		}
	}
	c := convlog.Group(m.Group)
	if !asked || cv.Log().Open(c) != nil || cv.Log().Participant(c, cv.Log().Self()) {
		return
	}
	b.markEnded(m.Group, "refused")
	a.noteRefusedHere(m.Group, m.Nonce)
}

// noteRefusedHere keeps that this node was refused a link of a group, also when its line is removed:
// the next attempt by the same link within refuseEvery names the reason at once. Another link may be the
// word of a lifted ban, so it starts as any other.
func (a *App) noteRefusedHere(group, nonce string) {
	now := a.cfg.Clock.Now()
	a.hmu.Lock()
	defer a.hmu.Unlock()
	if a.refusedHere == nil {
		a.refusedHere = map[string]time.Time{}
	}
	for g, t := range a.refusedHere {
		if now.Sub(t) >= refuseEvery {
			delete(a.refusedHere, g)
		}
	}
	a.refusedHere[group+"/"+nonce] = now
}

func (a *App) forgetRefusedHere(group string) {
	a.hmu.Lock()
	defer a.hmu.Unlock()
	for k := range a.refusedHere {
		if strings.HasPrefix(k, group+"/") {
			delete(a.refusedHere, k)
		}
	}
}

func (a *App) refusedLately(group, nonce string) bool {
	a.hmu.Lock()
	defer a.hmu.Unlock()
	t, ok := a.refusedHere[group+"/"+nonce]
	return ok && a.cfg.Clock.Now().Sub(t) < refuseEvery
}

// needsApproval says whether a request by inv waits for a person's decision: the link asks for one
// and pub is not in the group.
func needsApproval(cv Convs, c convlog.Conv, inv convlog.Invite, pub [32]byte) bool {
	return inv.Approval && !isMember(cv, c, pub)
}

// isMember says whether pub is in the group.
func isMember(cv Convs, c convlog.Conv, pub [32]byte) bool {
	return cv.Log().Participant(c, types.PeerPubKeyToID(pub))
}

// OnGroupMessage takes a join message of chat/2 (a newcomer's request to the maker of an invitation);
// it reports whether the message was one, so that it is not shown as a chat message. Wire it where
// the runtime takes chat/2 messages, after the conversation engine. Every refusal is silence.
func (a *App) OnGroupMessage(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) bool {
	md := pm.GetMetadata()
	if strings.HasPrefix(md, refusePrefix) {
		a.onRefusal(from, md)
		return true
	}
	if !strings.HasPrefix(md, joinPrefix) {
		return false
	}
	if _, _, err := a.groupEnv(); err != nil || len(md) > maxJoinMsg {
		return true
	}
	var m joinMsg
	if json.Unmarshal([]byte(md[len(joinPrefix):]), &m) != nil || m.V != 1 {
		return true
	}
	pub, ok := keyOfHex(m.Pub)
	if !ok || convsync.NodeOf(pub) != from {
		return true
	}
	cv, c, inv, ok, banned := a.joinCheck(m, pub)
	if ok && banned {
		a.refuseJoin(ctx, m, pub)
		return true
	}
	if !ok {
		return true
	}
	switch {
	case needsApproval(cv, c, inv, pub):
		a.noteRequest(c, pub, inv)
	case a.handOrQueue(m, pub, isMember(cv, c, pub)): // a participant too: a device that lost its copy
		a.handOver(ctx, cv, c, pub)
	default:
		a.serveJoinQueue(ctx)
	}
	return true
}

func (a *App) forgetHanded(group string, pub [32]byte) {
	a.hmu.Lock()
	delete(a.handed, group+"/"+hex.EncodeToString(pub[:]))
	a.hmu.Unlock()
}

// handBucket is what a group may hand over now, kept as the time that earned it: handOverCost for each hand-over.
type handBucket struct {
	earned time.Duration
	at     time.Time
}

// takeHandOverLocked takes one hand-over from the group's bucket: handOverBurst at most are kept, and one more is earned every
// handOverCost. a.hmu is held. There is one bucket per group this node keeps.
func (a *App) takeHandOverLocked(group string, now time.Time) bool {
	const full = handOverBurst * handOverCost
	if a.handRate == nil {
		a.handRate = map[string]*handBucket{}
	}
	b := a.handRate[group]
	if b == nil {
		b = &handBucket{earned: full, at: now}
		a.handRate[group] = b
	}
	if d := now.Sub(b.at); d > 0 {
		b.earned = min(full, b.earned+min(d, full))
		b.at = now
	}
	if b.earned < handOverCost {
		return false
	}
	b.earned -= handOverCost
	return true
}
