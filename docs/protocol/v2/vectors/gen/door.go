package main

// Vectors of the door of a voice room (door.json): the bound call id and the door ticket of
// services.md §9.4. Written from the specification, not from the Go code: the implementation's
// test checks these bytes. Added alongside the other files; nothing that exists changes.

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
)

const (
	doorTicketDomain = "echofog/call2/door-ticket"
	doorIDDomain     = "echofog/call2/door-id"
	doorMagic        = "EFDT"
	doorTicketVer    = 1
	doorMaxLife      = 30  // seconds, not_after - issued_at
	doorSkew         = 5   // seconds a ticket may be dated in the verifier's future
	doorMaxField     = 64  // bytes of call id, group and room
	doorMaxTicket    = 400 // bytes of the whole ticket
)

// doorSeeds logs every seed the file uses, as the other vector files do.
var doorSeeds = &seedLog{}

func doorSeed(name string) []byte { return doorSeeds.get("door " + name) }

func lp8(b []byte) []byte {
	if len(b) > doorMaxField {
		panic("door field too long")
	}
	return append([]byte{byte(len(b))}, b...)
}

// doorCallID is the id of a call with a door: it commits to the starter, the group, the room and a
// salt, so only the starter can announce a call under it (§9.4.3).
func doorCallID(host []byte, group, room string, salt []byte) string {
	h := sha(
		[]byte(doorIDDomain), host, lp8([]byte(group)), lp8([]byte(room)), salt)
	return hex.EncodeToString(h)
}

type doorTicket struct {
	ver                 byte
	callID, group, room string
	peer, knockerNode   []byte
	openerAkey          []byte
	issuedAt, notAfter  uint64
	nonce               []byte
}

func (t doorTicket) body() []byte {
	return cat([]byte(doorMagic), []byte{t.ver}, lp8([]byte(t.callID)), lp8([]byte(t.group)), lp8([]byte(t.room)),
		t.peer, t.knockerNode, t.openerAkey, u64(t.issuedAt), u64(t.notAfter), t.nonce)
}

func (t doorTicket) sign(opener signer) []byte {
	body := t.body()
	sig := ed25519.Sign(opener.priv, cat([]byte(doorTicketDomain), body))
	return cat(body, sig)
}

// doorContext is what the coordinator knows when a join with a ticket arrives.
type doorContext struct {
	now                 uint64
	callID, group, room string
	joinPeer, joinNode  []byte
	host                []byte   // node id of the starter, from the bound call id
	admins              [][]byte // node ids that may open the door as moderators
	used                [][]byte // nonces already taken
}

// doorVerify is the reference verification of §9.4.5: cheap checks first, the signature last. It
// returns "" for accept, or the first reason for refusal (the reason is for tests; on the wire every
// refusal is silence).
func doorVerify(raw []byte, c doorContext) string {
	if len(raw) > doorMaxTicket || len(raw) < len(doorMagic)+1 {
		return "length"
	}
	p := raw
	take := func(n int) []byte {
		if len(p) < n {
			return nil
		}
		b := p[:n]
		p = p[n:]
		return b
	}
	takeLP := func() ([]byte, bool) {
		l := take(1)
		if l == nil || int(l[0]) > doorMaxField {
			return nil, false
		}
		if l[0] == 0 {
			return []byte{}, true
		}
		b := take(int(l[0]))
		return b, b != nil
	}
	if !bytes.Equal(take(4), []byte(doorMagic)) {
		return "magic"
	}
	ver := take(1)
	if ver == nil || ver[0] != doorTicketVer {
		return "version"
	}
	callID, ok1 := takeLP()
	group, ok2 := takeLP()
	room, ok3 := takeLP()
	if !ok1 || !ok2 || !ok3 {
		return "malformed"
	}
	peer, node, akey := take(32), take(32), take(33)
	issuedB, afterB, nonce := take(8), take(8), take(16)
	if peer == nil || node == nil || akey == nil || issuedB == nil || afterB == nil || nonce == nil {
		return "malformed"
	}
	body := raw[:len(raw)-len(p)]
	sig := p
	if len(sig) != 64 {
		return "malformed"
	}
	be := func(b []byte) uint64 {
		var v uint64
		for _, x := range b {
			v = v<<8 | uint64(x)
		}
		return v
	}
	issued, after := be(issuedB), be(afterB)
	switch {
	case after <= issued || after-issued > doorMaxLife:
		return "lifetime"
	case string(callID) != c.callID || string(group) != c.group || string(room) != c.room:
		return "other call"
	case !bytes.Equal(peer, c.joinPeer) || !bytes.Equal(node, c.joinNode):
		return "other knocker"
	case issued > c.now+doorSkew:
		return "from the future"
	case c.now > after:
		return "expired"
	}
	for _, u := range c.used {
		if bytes.Equal(u, nonce) {
			return "used"
		}
	}
	opener := sha(akey)
	okSigner := bytes.Equal(opener, c.host)
	for _, a := range c.admins {
		okSigner = okSigner || bytes.Equal(opener, a)
	}
	if !okSigner {
		return "signer"
	}
	if akey[0] != 0x01 || !ed25519.Verify(ed25519.PublicKey(akey[1:]), cat([]byte(doorTicketDomain), body), sig) {
		return "signature"
	}
	return ""
}

func genDoor() any {
	doorSeeds = &seedLog{}
	use := func(name string) signer { return newSigner(doorSeed(name)) }
	host, admin, outsider, knocker := use("host"), use("admin"), use("outsider"), use("knocker")
	salt := doorSeed("call salt")[:16]
	group, room := "g-7f3a", "voice-1"
	callID := doorCallID(host.nodeID(), group, room, salt)
	peer := doorSeed("knocker device")
	const issued = uint64(1793664000)
	baseNonce := doorSeed("nonce 1")[:16]

	good := doorTicket{ver: doorTicketVer, callID: callID, group: group, room: room, peer: peer,
		knockerNode: knocker.nodeID(), openerAkey: host.akey(), issuedAt: issued, notAfter: issued + doorMaxLife, nonce: baseNonce}
	ctx := doorContext{now: issued + 10, callID: callID, group: group, room: room, joinPeer: peer,
		joinNode: knocker.nodeID(), host: host.nodeID(), admins: [][]byte{admin.nodeID()}}

	type vcase struct {
		name, desc string
		raw        []byte
		ctx        doorContext
		want       string // "" accept, otherwise the reason (informative)
	}
	var cases []vcase
	add := func(name, desc string, raw []byte, c doorContext, want string) {
		got := doorVerify(raw, c)
		check(got == want, "door vector "+name+": reference verdict "+got+", wanted "+want)
		cases = append(cases, vcase{name, desc, raw, c, want})
	}
	with := func(f func(*doorTicket)) doorTicket { t := good; f(&t); return t }
	ctxWith := func(f func(*doorContext)) doorContext { c := ctx; f(&c); return c }

	add("host-opens", "the starter opens the door; 10 s after issue", good.sign(host), ctx, "")
	add("admin-opens", "a moderator of the group opens it",
		with(func(t *doorTicket) { t.openerAkey = admin.akey(); t.nonce = doorSeed("nonce 2")[:16] }).sign(admin), ctx, "")
	add("at-the-end", "the last second of the ticket still counts", good.sign(host), ctxWith(func(c *doorContext) { c.now = issued + doorMaxLife }), "")
	add("dated-five-seconds-ahead", "a ticket dated up to 5 s after the coordinator's clock is taken",
		good.sign(host), ctxWith(func(c *doorContext) { c.now = issued - doorSkew }), "")
	add("expired", "one second after not_after", good.sign(host), ctxWith(func(c *doorContext) { c.now = issued + doorMaxLife + 1 }), "expired")
	add("dated-six-seconds-ahead", "dated more than 5 s after the coordinator's clock",
		good.sign(host), ctxWith(func(c *doorContext) { c.now = issued - doorSkew - 1 }), "from the future")
	add("life-of-31-seconds", "not_after − issued_at is 31 s: the ticket is malformed, whoever signed it",
		with(func(t *doorTicket) { t.notAfter = issued + doorMaxLife + 1 }).sign(host), ctx, "lifetime")
	add("no-life", "not_after equals issued_at",
		with(func(t *doorTicket) { t.notAfter = issued }).sign(host), ctx, "lifetime")
	add("for-another-device", "the join comes from another device than the ticket names",
		good.sign(host), ctxWith(func(c *doorContext) { c.joinPeer = doorSeed("other device") }), "other knocker")
	add("for-another-account", "the device is right, the account behind it is not",
		good.sign(host), ctxWith(func(c *doorContext) { c.joinNode = outsider.nodeID() }), "other knocker")
	add("another-call", "the coordinator's call has another id",
		good.sign(host), ctxWith(func(c *doorContext) { c.callID = doorCallID(host.nodeID(), group, room, doorSeed("other salt")[:16]) }), "other call")
	add("another-room", "the ticket is for the same group's other room",
		with(func(t *doorTicket) { t.room = "voice-2" }).sign(host), ctx, "other call")
	add("signer-is-no-one", "a valid signature of somebody who is neither the starter nor a moderator",
		with(func(t *doorTicket) { t.openerAkey = outsider.akey() }).sign(outsider), ctx, "signer")
	add("starter-named-but-not-signing", "the ticket names the starter's key and carries the outsider's signature",
		func() []byte {
			raw := good.sign(outsider)
			return raw
		}(), ctx, "signature")
	flipped := good.sign(host)
	flipped[len(flipped)-1] ^= 1
	add("flipped-signature", "one bit of the signature changed", flipped, ctx, "signature")
	flippedBody := good.sign(host)
	flippedBody[10] ^= 1 // inside the call id
	add("flipped-body", "one bit of the body changed under the original signature", flippedBody, ctx, "other call")
	add("unknown-version", "version 2 is not read", with(func(t *doorTicket) { t.ver = 2 }).sign(host), ctx, "version")
	add("truncated", "the last byte missing", good.sign(host)[:len(good.sign(host))-1], ctx, "malformed")
	add("trailing-byte", "a byte after the signature", append(good.sign(host), 0), ctx, "malformed")
	add("too-long", "more than 400 bytes", append(good.sign(host), make([]byte, 400)...), ctx, "length")
	add("replay", "the nonce was already taken by an earlier join", good.sign(host),
		ctxWith(func(c *doorContext) { c.used = [][]byte{baseNonce} }), "used")

	out := []any{}
	for _, c := range cases {
		adm := []any{}
		for _, a := range c.ctx.admins {
			adm = append(adm, hx(a))
		}
		used := []any{}
		for _, u := range c.ctx.used {
			used = append(used, hx(u))
		}
		verdict := "accept"
		if c.want != "" {
			verdict = "refuse"
		}
		out = append(out, O{
			{"name", c.name}, {"description", c.desc}, {"ticket", hx(c.raw)},
			{"context", O{{"now", c.ctx.now}, {"call_id", c.ctx.callID}, {"group", c.ctx.group}, {"room", c.ctx.room},
				{"join_peer", hx(c.ctx.joinPeer)}, {"join_node", hx(c.ctx.joinNode)}, {"host_node", hx(c.ctx.host)},
				{"admin_nodes", adm}, {"used_nonces", used}}},
			{"verdict", verdict}, {"reason_for_tests", c.want},
		})
	}

	// the bound call id: only the starter's announcement may carry it
	other := doorCallID(outsider.nodeID(), group, room, salt)
	check(other != callID, "the id commits to the starter")
	ids := O{
		{"domain", doorIDDomain},
		{"host_node", hx(host.nodeID())}, {"group", group}, {"room", room}, {"salt", hx(salt)},
		{"call_id", callID},
		{"same_inputs_other_starter", O{{"host_node", hx(outsider.nodeID())}, {"call_id", other}}},
		{"group_call_empty_room", O{{"room", ""}, {"call_id", doorCallID(host.nodeID(), group, "", salt)}}},
	}

	return O{
		{"description", "door tickets and bound call ids of services.md §9.4; times are unix seconds"},
		{"seeds", doorSeeds.o},
		{"keys", O{{"host_akey", hx(host.akey())}, {"admin_akey", hx(admin.akey())}, {"outsider_akey", hx(outsider.akey())},
			{"knocker_node", hx(knocker.nodeID())}}},
		{"ticket_layout", "\"EFDT\" ‖ ver(1) ‖ lp8(call_id) ‖ lp8(group) ‖ lp8(room) ‖ peer(32) ‖ knocker_node(32) ‖ opener_akey(33) ‖ issued_at(u64) ‖ not_after(u64) ‖ nonce(16) ‖ sig(64); sig = Ed25519(opener key, \"" + doorTicketDomain + "\" ‖ every byte before sig)"},
		{"call_id", ids},
		{"tickets", out},
	}
}
