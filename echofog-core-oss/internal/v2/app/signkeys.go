package app

import (
	"encoding/base64"
	"encoding/hex"
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// CALL-SIGN-1 (call-events.md `sk`): a member announces the Ed25519 key it signs the units of a call with in its own `call`
// and `alive`, and the others keep it. The sender of the message is the account that chat/2 authenticated, so the key is
// the one that account chose for itself, never one a coordinator names for it. The call layer checks the list of signers a
// coordinator hands out against this map (services/call/mediakey.go).

// maxSignKeys bounds the keys kept per call.
const maxSignKeys = 512

type signKey struct {
	key [32]byte
	ts  int64
}

// SignAnnouncer is what the app asks for the `sk` of its own call and alive messages.
type SignAnnouncer interface {
	// SignAnnounce returns sk (base64url, no padding, 43 characters) for a call, or "" when this node signs nothing.
	SignAnnounce(callID string) string
}

type signHolder struct{ s SignAnnouncer }

// SetSignAnnouncer sets who tells the app what `sk` to announce (nil: nothing).
func (a *App) SetSignAnnouncer(s SignAnnouncer) { a.sg.Store(&signHolder{s: s}) }

func (a *App) signAnnounce(callID string) string {
	h := a.sg.Load()
	if h == nil || h.s == nil {
		return ""
	}
	return h.s.SignAnnounce(callID)
}

type signListener struct{ f func(callID string) }

// SetSignListener sets what runs when a member's announced signing key changes (after the app's locks are released).
func (a *App) SetSignListener(f func(callID string)) { a.sgl.Store(&signListener{f: f}) }

// signRecheckEvery spaces out the rechecks of one call: a flood of announcements, or a member that changes its key in every
// one, costs at most a few checks a second; a check that was held back runs once the interval is over (never lost).
const signRecheckEvery = 250 * time.Millisecond

type signRecheck struct {
	last    time.Time
	pending bool
}

func (a *App) signChanged(callID string) {
	l := a.sgl.Load()
	if l == nil || l.f == nil {
		return
	}
	a.sgMu.Lock()
	if a.sgRe == nil {
		a.sgRe = map[string]*signRecheck{}
	}
	r := a.sgRe[callID]
	if r == nil {
		if len(a.sgRe) >= maxCallSenders { // bounded: a flood of call ids does not grow it
			a.sgMu.Unlock()
			return
		}
		r = &signRecheck{}
		a.sgRe[callID] = r
	}
	now := time.Now()
	if wait := signRecheckEvery - now.Sub(r.last); wait > 0 {
		if !r.pending {
			r.pending = true
			time.AfterFunc(wait, func() {
				a.sgMu.Lock()
				r.pending, r.last = false, time.Now()
				a.sgMu.Unlock()
				l.f(callID)
			})
		}
		a.sgMu.Unlock()
		return
	}
	r.last = now
	a.sgMu.Unlock()
	l.f(callID)
}

// decodeSK reads an `sk` member: 43 characters of base64url that decode to 32 bytes.
func decodeSK(s string) ([32]byte, bool) {
	var out [32]byte
	if len(s) != 43 {
		return out, false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return out, false
	}
	copy(out[:], b)
	return out, true
}

// noteSign keeps the signing key a member announced: the key of the announcement with the greatest sender timestamp, never
// the latest to arrive. An announcement without a valid `sk` takes the key away only when it is newer than the one kept (a
// member that came back as a build that does not sign); a malformed key changes nothing. It reports whether the key of the
// member changed. Call with gc.mu held.
func (a *App) noteSign(g *gcall, w *callWire, fromHex string, ts int64) (changed bool) {
	if w.SK == "" {
		if old, have := g.sign[fromHex]; have && ts > old.ts {
			delete(g.sign, fromHex)
			return true
		}
		return false
	}
	k, ok := decodeSK(w.SK)
	if !ok {
		return false
	}
	old, have := g.sign[fromHex]
	if have && ts < old.ts {
		return false
	}
	if !have && len(g.sign) >= maxSignKeys {
		return false
	}
	if g.sign == nil {
		g.sign = map[string]signKey{}
	}
	g.sign[fromHex] = signKey{key: k, ts: ts}
	return !have || old.key != k
}

// forgetSign drops the key of a member that left the call. Call with gc.mu held.
func (a *App) forgetSign(g *gcall, fromHex string) { delete(g.sign, fromHex) }

// SignKeyOf is the signing key a member (a node ID in hex) announced in the call, if any. The books may hold more than one
// call under an id (a member of the group can announce a known id in another room): every one is read and the newest
// announcement wins, so that a second call can neither hide the key nor replace it.
func (a *App) SignKeyOf(callID, node string) ([]byte, bool) {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	var best signKey
	found := false
	for _, g := range a.gc.m {
		if g == nil || g.CallID != callID {
			continue
		}
		if k, ok := g.sign[node]; ok && (!found || k.ts > best.ts) {
			best, found = k, true
		}
	}
	if !found {
		return nil, false
	}
	return append([]byte(nil), best.key[:]...), true
}

// SignDirectory adapts the app's map to the call layer's: a call peer is a device, the map is by account.
type signDirectory struct {
	a    *App
	node func(device [32]byte) ([32]byte, bool)
}

func (d signDirectory) SignKeyOf(callID string, peer types.PeerID) ([]byte, bool) {
	n, ok := d.node([32]byte(peer))
	if !ok {
		return nil, false
	}
	return d.a.SignKeyOf(callID, hex.EncodeToString(n[:]))
}

// signAnnouncer announces the key the call layer signs this node's units with.
type signAnnouncer struct{ c *Calls }

func (s signAnnouncer) SignAnnounce(callID string) string {
	k := s.c.cm.SignPublic(managerRoomID(callID))
	if len(k) != 32 {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(k)
}

// EnableSign wires the signing keys of a call: this node announces its own, and the call layer checks the keys a
// coordinator names against the ones the members announced. A host that cannot tell the account behind a device has the
// check off (the list is taken as named, as before).
func (c *Calls) EnableSign(a *App) {
	if a == nil {
		return
	}
	a.SetSignAnnouncer(signAnnouncer{c})
	a.SetSignListener(func(callID string) { c.cm.SignKeysChanged(managerRoomID(callID)) })
	if h, ok := c.host.(interface {
		NodeOfDevice(device [32]byte) ([32]byte, bool)
	}); ok {
		c.cm.SetSignDirectory(signDirectory{a: a, node: h.NodeOfDevice})
	}
}
