package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// ---- join requests -------------------------------------------------------------------------------------------

type requestRec struct {
	Pub   string `json:"pub"`
	TS    int64  `json:"ts"`
	Via   string `json:"via"`
	Label string `json:"label,omitempty"`
}

func requestKey(group, node string) []byte { return []byte(requestPrefix + group + "/" + node) }

func declinedKey(group, node, nonce string) []byte {
	return []byte(declinedPrefix + group + "/" + node + "/" + nonce)
}

// declined says whether the request of node by this invitation was declined within requestTTL.
func (a *App) declined(group, node, nonce string) bool {
	raw, err := a.cfg.Store.Get(declinedKey(group, node, nonce))
	if err != nil {
		return false
	}
	ts, err := strconv.ParseInt(string(raw), 10, 64)
	return err == nil && !a.expired(ts)
}

// noteRequest keeps a newcomer's request when we may decide on it.
func (a *App) noteRequest(c convlog.Conv, pub [32]byte, inv convlog.Invite) {
	l := a.cfg.Convs.Log()
	if !l.RightsOf(c, l.Self()).Roles {
		return
	}
	if a.keepRequest(c.Group, pub, inv) {
		a.emitGroup(GroupEvent{Kind: "requests", Group: c.Group, From: nodeHexOfPub(pub)})
	}
}

// keepRequest writes a request within the limits and reports whether it is a new one. The limits are
// counted and the request written in one step: join messages come in on many streams at once.
func (a *App) keepRequest(group string, pub [32]byte, inv convlog.Invite) bool {
	a.reqMu.Lock()
	defer a.reqMu.Unlock()
	if a.declined(group, nodeHexOfPub(pub), inv.N) {
		return false
	}
	prefix := []byte(requestPrefix + group + "/")
	key := requestKey(group, nodeHexOfPub(pub))
	es, err := a.cfg.Store.Scan(prefix, maxJoinRequests)
	if err != nil || len(es) >= maxJoinRequests {
		return false
	}
	ofInvite := 0
	for _, e := range es {
		var r requestRec
		if json.Unmarshal(e.Value, &r) == nil && r.Via == inv.N && !a.expired(r.TS) {
			ofInvite++
		}
	}
	if ofInvite >= maxRequestsPerInvite {
		return false
	}
	if old, err := a.cfg.Store.Get(key); err == nil {
		var r requestRec
		if json.Unmarshal(old, &r) == nil && !a.expired(r.TS) {
			return false
		}
	}
	raw, err := json.Marshal(requestRec{Pub: hex.EncodeToString(pub[:]), TS: a.cfg.Clock.Now().Unix(), Via: inv.N, Label: inv.Label})
	return err == nil && a.cfg.Store.PutTTL(key, raw, requestTTL) == nil
}

// declineRequest keeps the word that the request was declined and drops it.
func (a *App) declineRequest(group, node, via string) error {
	a.reqMu.Lock()
	defer a.reqMu.Unlock()
	ts := []byte(strconv.FormatInt(a.cfg.Clock.Now().Unix(), 10))
	if err := a.cfg.Store.PutTTL(declinedKey(group, node, via), ts, requestTTL); err != nil {
		return err
	}
	return a.cfg.Store.Delete(requestKey(group, node))
}

// expired tells whether a request made at ts (unix seconds) has waited too long.
func (a *App) expired(ts int64) bool {
	return a.cfg.Clock.Now().Sub(time.Unix(ts, 0)) >= requestTTL
}

func (a *App) dropRequests(group string) {
	for _, prefix := range []string{requestPrefix, declinedPrefix} {
		es, err := a.cfg.Store.Scan([]byte(prefix+group+"/"), maxJoinRequests)
		if err != nil {
			continue
		}
		for _, e := range es {
			_ = a.cfg.Store.Delete(e.Key)
		}
	}
}

// GroupJoinRequests lists the newcomers waiting for a decision, the oldest first.
func (a *App) GroupJoinRequests(id string) ([]JoinRequest, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	es, err := a.cfg.Store.Scan([]byte(requestPrefix+id+"/"), maxJoinRequests)
	if err != nil {
		return nil, err
	}
	var out []JoinRequest
	for _, e := range es {
		var r requestRec
		if json.Unmarshal(e.Value, &r) != nil {
			continue
		}
		if a.expired(r.TS) {
			_ = a.cfg.Store.Delete(e.Key)
			continue
		}
		pub, ok := keyOfHex(r.Pub)
		if !ok {
			continue
		}
		if cv.Log().Participant(c, types.PeerPubKeyToID(pub)) {
			_ = a.cfg.Store.Delete(e.Key) // somebody else who may let in did
			continue
		}
		name, avatar := a.spaceProfile(types.PeerPubKeyToID(pub))
		out = append(out, JoinRequest{Node: nodeHexOfPub(pub), TS: r.TS, Invite: r.Label, Name: name, Avatar: avatar})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out, nil
}

// GroupJoinDecide accepts or declines a request. A declined newcomer is told nothing.
func (a *App) GroupJoinDecide(ctx context.Context, id, node string, accept bool) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	key := requestKey(id, node)
	raw, err := a.cfg.Store.Get(key)
	if err != nil {
		return ErrRequest
	}
	var r requestRec
	if json.Unmarshal(raw, &r) != nil {
		_ = a.cfg.Store.Delete(key)
		return ErrRequest
	}
	pub, ok := keyOfHex(r.Pub)
	if !ok || a.expired(r.TS) {
		_ = a.cfg.Store.Delete(key)
		return ErrRequest
	}
	if cv.Log().Participant(c, types.PeerPubKeyToID(pub)) {
		_ = a.cfg.Store.Delete(key) // let in already: nothing to decide
		a.emitGroup(GroupEvent{Kind: "requests", Group: id})
		return nil
	}
	if !accept {
		err := a.declineRequest(id, node, r.Via)
		a.emitGroup(GroupEvent{Kind: "requests", Group: id})
		return err
	}
	ev, err := a.memberEvent(cv, c, &convlog.MemberBody{Action: convlog.MemberJoin, Member: pub[:], Via: r.Via})
	if err != nil {
		return err
	}
	_ = a.cfg.Store.Delete(key)
	a.publishGroup(ctx, cv, c, ev)
	a.handOver(ctx, cv, c, pub)
	a.emitGroup(GroupEvent{Kind: "requests", Group: id})
	return nil
}
