# Reaching a node without a listener (reach card)

**Draft — awaiting the architect's decision (черновик до решения архитектора).** Nothing here is
normative; [objects.md](../objects.md), [services.md](../services.md), [handshake.md](../handshake.md),
[wire.md](../wire.md) and [registries.md](../registries.md) are unchanged. §6 lists every change of
the wire this draft needs.

## 1. Problem and scope

A **reach-only node** has no listener of its own: no address it can put into a card. This is the
default desktop behind NAT. Today it has no contact link, publishes nothing, and nobody who does not
already hold a session with it can open one — not a contact, not a member of the same space.

The relay already has the missing piece: rendezvous IDs ([services.md](../services.md) §6.3) let a
node be reached through its entry node R by whoever holds a shared secret. This draft applies it to
(a) the contact link, (b) the space invitation and (c) members of one space.

Decisions taken before this draft: reach is carried by an invitation (objects.md §10.3) whose only
way to the node is a circuit through its entry node; public cards of such clients are **not**
published (D37 stays).

## 2. Reach-only node

- It is reach-only when it has no listener. This is a property of its configuration, not a user mode.
- Its peer card and invitation cards carry **no addresses and no masking keys**. Such cards are
  already valid ([objects.md](../objects.md) §3.2), and the carrier plan of such a card is "relay".
- Its peer card has flag `unlisted`, so a relay never serves it by node ID.
- As a responder it is a **hidden** node ([handshake.md](../handshake.md) §5): XK only, access proof
  required, uniform silent failure. It never accepts a circuit as a listed node.
- It keeps publishing nothing in the DHT ([dht.md](../dht.md) §7).
- It has an access manager (invitations and personal passes) without invitation listeners and without
  a contacts masking key.
- When it books a pass it stores the initiator's card, so the account and the device list of the new
  contact are known without a DHT lookup.

### 2.1 Prekeys: without a change here nothing is delivered

A chat message needs the recipient's prekeys on every attempt, the first one and every answer. A
reach-only node publishes none ([dht.md](../dht.md) §7), and BUNDLE_GET is allowed on **direct
sessions only** ([services.md](../services.md) §4.4; a relayed one is refused). Two reach-only nodes
have only relayed sessions, so neither can write to the other, and a public node cannot answer a
reach-only one that wrote to it over a relay.

Proposed (W6): a node also answers BUNDLE_GET on a relayed session that **was admitted by a pass or
was opened with one**, and only to the other end of that session. Quota: the existing 2 per minute
per session, plus 2 per minute and 20 per day per pass (per member account for a group pass). The
quota per network unit does not apply: every circuit arrives from R. One-time prekeys can then be
drained only by a holder of a pass, within the daily quota. Other relayed sessions stay refused.

Alternatives: carry the prekeys in PASS_GRANT (up to 8 KiB, pushed instead of asked, with no way to
ask again for a fresh one); carry them in the link (too large for a link).

## 3. The contact link

- The link is an invitation link (objects.md §10.1) with `s`; the card has scope `invite`, flags
  `unlisted | invite-scoped`, `invite_id = pass_id(S)` and no addresses. A card of 413 bytes gives a
  link of 576 characters.
- **One standing contact invitation per node**, multi-use with no bound on how many come by it over
  its life (architect, 2026-12-01: a posted link must still work for whoever comes later; the bounds
  are on those held at once: 64 live circuits on it, §5, and 100 strangers not accepted, §4), card lifetime 30
  days (D12). A new one is made when less than 7 days remain; the old one stays valid to its own end.
  Asking for the link again returns the same link.
- **Revoking the link** revokes the standing invitation. Contacts keep their personal passes.
- Each contact gets its **own** personal pass in the first session. The invitation secret is for the
  first entry only.

## 4. After the first session: passes in both directions

[handshake.md](../handshake.md) §5 says the hidden node gives the contact a personal pass "over that
session", but no frame carries it. Both directions are needed: when both ends are reach-only, either
side may have to open the next session.

- `PASS_GRANT` (§6, W1) gives the receiver a secret with which it can reach the **sender**, and only
  the sender.
- Who sends it: the responder after it booked a pass (invitation redeemed or personal pass renewed);
  the initiator, if it is reach-only itself, on a session it opened with a pass. For the second case
  the initiator makes a personal pass for the responder's node in its own access manager.
- A receiver accepts a grant only on a session that was admitted by a pass or opened with one, stores
  it under the authenticated device ID of that session, and never under any ID named in a payload. It
  accepts at most one grant per session per minute. A grant on any other session is ignored.
- **No grant on a group-pass session** (§7), in either direction, until the user adds the other side
  as a contact. Otherwise a member would keep a personal way in after being removed from the space.
- **Redeemed is not accepted.** Whoever redeems a posted link gets a pass, because the answer has to
  find them, but stays a stranger until the user accepts the request. Such passes have no right to
  address exchange (§5), come last for registration slots, are limited (100 at once, 30 new ones an
  hour; architect, 2026-12-01, Р-L3: one link is posted for many people) and expire in 7 days unless
  accepted.
- **A newcomer by a space link is not one of the counted strangers** (architect, 2026-12-01, Р-L2).
  The invitation that a space link carries is marked as such by its maker; whoever redeems it gets a
  pass with the rights of a stranger (above) and the same 7 days, outside the two limits: the entries
  of the invitation bound it. Once in, it is admitted by membership and `S_g` (§7). When the account
  is removed from a space, every member revokes the passes it got that way and has not accepted since,
  and closes the sessions they admitted.
- The **reach store** of a node maps a device ID to `{secret, not_after, via}`. It is kept encrypted
  like the pass records and never logged.
- A dial through a relay to a device with an entry in the reach store uses its secret:
  XK with the access proof, `CONNECT{target_kind = 1, target = rid(S, day), expect}`.
- Deleting or blocking a contact deletes its reach entry and revokes the pass issued to it.

## 5. Registration and answering at R

- A reach-only node registers, at every relay it dialed, the rendezvous IDs of: its active
  invitations that still have entries, its group passes (§7) and its active personal passes. This
  includes unredeemed invitations, which are not registered today.
- R holds at most 256 IDs per node and each secret takes two (today and tomorrow): **128 secrets**.
  Order when there are more: invitations, then personal passes of accepted contacts by last use, then
  group passes, then passes of redeemers not yet accepted. The node reports how many did not fit.
- R has no frame that removes an ID, so every new secret costs two slots until its day ends. A node
  therefore budgets new secrets (proposed: 4 rotations per space and 16 per node a day, further ones
  merged into the next) and registers tomorrow's IDs only in the last 2 hours of a day, which leaves
  the headroom.
- A new pass is registered at once, not at the next poll, and a link is handed out only after at
  least one relay has answered REGISTERED for it. A revoked pass stops being answered at once.
- **INCOMING is checked before ACCEPT:** the node answers REFUSE unless `INCOMING.target` is a
  rendezvous ID (today or tomorrow, and yesterday during the first 2 hours) of a pass that is active
  now. R keeps registrations until their day ends, and there is no frame that removes one, so this
  check is what makes a revocation take effect. R turns REFUSE into the uniform refusal.
- **No address exchange** with anyone the user has not accepted: `ACCEPT{want_addr = false}` for
  circuits on an invitation ID, a group ID or the personal ID of a redeemer not yet accepted, and no
  `CONNECT{want_addr}` when dialing with a link or group secret. Otherwise the holder of a posted
  link could learn the node's IP through `PEER_ADDR`. Only the personal ID of an accepted contact may
  agree. A dial by the personal pass of an accepted contact may ask even when the newest card of the
  peer this node holds is the invitation card of the link.
- **A reach entry wins over a stored address.** When the reach store holds a secret for a device, a
  relay dial to it always uses the rendezvous ID, also if an older card of the device still has
  addresses (a node that used to listen). A dial by node ID would be refused.
- At most 2 handshakes at once per rendezvous ID, inside the existing limit of 8 answered circuits.
- On one invitation (its IDs of every day together) the node keeps at most **2 live circuits per
  caller** and **64 in all** (architect, 2026-12-01, Р-L1). The caller is `INCOMING.source`; circuits
  without it (no `CONNECT.expect`) count as one caller. A place is freed when the circuit ends: at
  once when either side closes the session over it, within 60 s when the other side falls silent
  (wire.md §8.3), and in any case when R closes a circuit idle for 5 minutes. R's own limit of 16
  circuits per session (§7.4) stays.

### 5.1 Entry nodes of the two ends

If both ends hold a session with the same R, nothing more is needed: a dialer already tries every
relay it is connected to. Otherwise the dialer has to know R of the target: field `via` (§6, W2).
A dialer tries the `via` relays first, then its own.

**`via` never opens a connection by itself.** It is written by the other side, and a direct session to
a relay of their choice shows them the dialer's IP address. A dialer uses a `via` relay only if it
already holds a session with it or knows it from the signed entry list; a new one is dialed only on an
explicit action of the user (opening a link, after the relay was shown). Automatic work (group sync,
retries) never dials an unknown relay.

**Change of R.** A node whose entry nodes change issues a new peer card with the new `via` and pushes
it with CARD_UPDATE to every live session, then dials contacts that have no live session. A pair heals
as long as one side keeps its entry. If both ends move while they have no session, they need a new
link or a mailbox.

**Reconnecting.** A session that ends is opened again on demand (a message to send, a call, a sync),
with the usual backoff. When a session to a device comes up, queued chat items for it are retried at
once, and the "bundle already asked" mark of that device is cleared.

**Route policy.** An address-less card is classed as foreign. Where the policy demands an entry in the
client's own country, only such a relay is used; with only a foreign entry the dial fails with the
existing "no domestic entry" answer.

## 6. Changes of the wire

None is needed for the link itself (§2, §3): the card, the link and the relay frames used for it exist.

| # | Change | Needed for | Old peers |
|---|---|---|---|
| W1 | Frame `0x0e PASS_GRANT`, stream 0, IGNORABLE; feature `0x0014 reach` | every session after the first | skip the frame |
| W2 | `NodeCard.via = 20` | ends with different entry nodes; change of R | keep the unknown field |
| W3 | `Connect.expect = 7`; feature `0x0015 bound-rendezvous` of R | protection of any secret held by more than one other party | an old R ignores the field and does not offer the feature, so shared secrets are not used through it |
| W4 | Group log event kind 14 `reach` | members of a space (§7) | keep and forward it as an unknown kind, under the limits of §7.3 |
| W5 | Space invitation `echofog-group:3:` field `c` = card **and** secret | space link of a reach-only author | already refused (new prefix) |
| W6 | BUNDLE_GET on a relayed session that has a pass (§2.1) | **any** chat between reach-only nodes | refused, as today |

**W1.** `message PassGrant { bytes secret = 1; uint64 not_after = 2; }`, `secret` 16 bytes,
`not_after` unix seconds, at most one year ahead; maximum payload 64 bytes. Sent only when feature
`reach` was negotiated. No new HKDF label, signature label or digest.

Alternative without a frame: both ends derive two secrets from `session_secret` of the redeeming
session (new HKDF labels, one per direction). It still needs the feature bit, ties renewal and
rotation to a handshake and changes what `session_secret` is used for. Not recommended.

**W2.** `repeated Via via = 20; message Via { bytes node = 1; bytes device = 2; }` — 32 bytes each,
at most 3, processed in `peer` and `invite` cards only, ignored in `public` cards. Signed with the
card. It adds about 70 bytes per entry.

**W3.** `bytes expect = 7;` in `Connect`, 32 bytes (the frame stays within 256):
`expect = HMAC-SHA256(rid, "echofog/relay2/expect" ‖ node_id of the target)`, a new label. With
`target_kind = 1`, R looks through **all** registrants of `rid` and connects only to one whose node
ID, as authenticated on its session with R, gives `expect`; none is the uniform refusal. R needs no
new state. The node ID is not sent in clear, so a relay where the target never registered learns it
only by guessing among nodes it already knows. An R that enforces this offers feature
`0x0015 bound-rendezvous`. **Fail closed:** the standing link and group secrets are registered and
dialed only at relays that offered it. Personal passes work with any relay. The entry nodes in use
have to be updated first.

**W3 as built at R** (accepted by the architect; the rest of this draft is still a draft):

- A node lists `0x0015` in both directions, because a feature is negotiated only when both ends
  list it. On a session a dialer opened to a relay it means that the relay honours `expect`.
- `expect` of any other length than 32 bytes is a protocol violation. With `target_kind = 0` it
  changes nothing.
- Without `expect`, a rendezvous `CONNECT` is served only if exactly one node besides the requester
  registered the ID. With two or more it is the uniform refusal.
- `INCOMING.source` is left empty on a rendezvous circuit without `expect`: no registrant passed a
  check, so none is told who calls (T1). `target_kind = 0` and `expect` circuits carry it as before.
- At most 2 circuits per (requester node, target node), whatever the target kind. The third is the
  uniform refusal, not `limit`: `limit` would tell that two rendezvous IDs lead to one node (T2).
- No frame removes an ID. When a node holds 256 and registers a new one, R drops an ID of that node
  which the node stopped naming: some later `REGISTER` of the node for the same day, at least 5 s
  (the REGISTER timeout) after the last one that carried the ID, did not carry it. The one unnamed
  longest goes first, and only as many as needed. With no such ID the answer is as before (the
  node is full). So a node sends the whole set of a day in each round (one frame holds the 128
  secrets of a day). The latest round of a day is never dropped. A revoked ID that nobody needs the
  slot of stays until its day ends: the `INCOMING` check of §5 is still what revokes (T13).
- R does not see which secrets are shared. A lone squatter of a shared ID is called by a dialer
  that sends no `expect`, though without learning its node ID: the fail-closed rule above is the
  dialer's duty.

**W4.** `Event.kind = 14`, body (architect, 2026-12-01 02:10; the earlier idea of a record without a
card was withdrawn: it could not open a session)
`message ReachBody { bytes card = 1; bytes secret = 2; bytes relay = 3; uint64 not_after = 4; }`:
`card` is an invitation card of the author's device, scope `invite`, at most 1024 bytes, no
addresses, `invite_id = pass_id(secret)`; `secret` (`S_g`) is 16 bytes, a group secret, never a
personal one; `relay` is the node ID of the entry node the author registered at; `not_after` is the end
of the card, unix seconds. An empty body withdraws the record. The event signature covers it as it
covers every body. The card's account must be the event's author (the reader checks it; the log checks
sizes only, so that its rules do not depend on the time). Conditions of the decision:
1. The one exception to objects.md §3.2: an `invite` card may be carried in a kind 14 event of a group
   log, inside the group's end-to-end encryption; it never leaves the group (no group file, no
   forwarding outside it).
2. When a member is removed or banned, every other member rotates its group pass (T11); the records of
   a removed member are not used.
3. A dial by `S_g` always carries `CONNECT.expect` for the node ID of the card, and goes only through a
   relay that offers `bound-rendezvous` (W3, fail closed).
4. One record per author counts: the latest one; the body of every other one is stripped from the log
   (its signature still verifies over the body hash), the body is at most 1152 bytes (4232 with the
   cards of anchors, 7.5), and at most 1000
   record events per author are taken.

Two rules of today's documents stand against W4 and have to be amended or avoided: invitation cards
are "never forwarded", and `unlisted` cards MUST NOT be passed to third parties
([objects.md](../objects.md) §3.2). A record could instead carry only the signed fields it needs
(device list, handshake key, `via`) in a new object that is not a card.

**A reach record never leaves the space.** The group file export ([group-file.md](../group-file.md))
takes every event of the log, and its file may have no password. Export MUST skip kind 14, and import
MUST ignore it.

**W5.** The new space invitation format carries the author's invitation card in `c`. A card alone
cannot be used: it holds `pass_id(S)`, not `S`. `c` therefore has to be `{card, s}` (or a whole
`echofog://join` link), covered by the invitation's new digest label.

### 6.1 Normative text that has to change besides the table

| Document | Today | With this draft |
|---|---|---|
| [handshake.md](../handshake.md) §5 | the hidden node gives a personal pass "over that session", no frame | W1, in both directions |
| [objects.md](../objects.md) §10.3 | invitations have masking keys and addresses; the contact gets a peer card with the contacts key | a reach-only node has neither |
| [objects.md](../objects.md) §3.2 | invitation and unlisted cards are never forwarded | see W4 |
| [services.md](../services.md) §6.3 | one rendezvous ID per contact | also invitations and group passes; W3 |
| [services.md](../services.md) §4.4 | BUNDLE_GET on direct sessions only | W6 |
| [registries.md](../registries.md) | — | frame `0x0e`, features `0x0014`, `0x0015`, label `echofog/relay2/expect`, event kind 14 |

## 7. Members of one space

### 7.1 Record

Each reach-only member publishes one `reach` event per space with a secret of its own for that space
(`S_g`). The latest `reach` event of an author counts. It travels inside the end-to-end encrypted
group log, so current members and later joiners get it. A member republishes before the card expires
and after its entry nodes change.

**How a record travels.** In a space of up to 50 members an event is carried by its **author only**:
nobody passes it on, and the anti-entropy exchange runs only when a member is admitted. So a newcomer
gets the records that exist with the history, and reaches those members itself; its own record then
reaches them over that session. A record renewed later travels only if the author can still reach
the others with what it knows. Two members whose records both went stale while they were apart never
hear from each other again, even if both talk to a third. Two local changes close this (no wire
change): start the anti-entropy exchange whenever a session between members comes up, and let every
member pass on `reach` events in spaces of any size.

**What REACH-2 does.** A member passes a fresh event (written within 5 minutes) on once, to at most
3 members it holds a session with, never back to the sender or to the author. One case goes to all
of them: a change of the members (kind `member`) received from its own author. A newcomer knows
nobody but who let it in when it writes its join, so that one is the only one who can tell the
others, and nothing compares the logs again while the sessions stay up. The receiver also starts
the anti-entropy exchange of that space with the author: when several join at once, the joins of the
others may reach a member before the newcomer's own does, and the newcomer, not a member there yet,
is sent none of them. At most 20 such events of one author at once, and one more every 5 s; past
that they go to 3, as any news, with no exchange.

**A newcomer asks too.** It does not rely on what is sent to it. After its join it compares the logs
of the space, both ways, with who let it in and with one more member picked at random: 1, 3, 7, 15,
25, 55 and 115 s after the join, and then no more. A member that does not count it a participant yet
answers nothing, and a later round asks again. These are the same sync messages as any other
exchange.

A receiver also has to learn a member's account without a DHT: a reach-only member publishes no
device list. It comes from the record.

### 7.2 Group pass

- A new pass kind: multi-use, never exchanged for a personal pass by itself, bound to one space.
- Admission needs both the access proof **and** that the initiator's account is a current member of
  that space (not removed, not banned). The check is local. A session admitted this way is closed when
  the account stops being a member.
- A session admitted by a group pass makes nobody a contact. A direct message over it is a message
  request, as from any stranger.
- **Rotation.** When a member is removed, banned or leaves, every other reach-only member makes a new
  `S_g`, revokes the old one at once and publishes a new record. Rotations within 10 minutes are
  merged.
- **Adding a member by key.** If the key belongs to a member of a shared space with a live `reach`
  record, "add contact" saves the contact with that record. The first session over it exchanges
  `PASS_GRANT` in both directions, so the contact no longer depends on the space.

### 7.3 Old builds

An older build treats an event of an unknown kind like a message: it is accepted only if its author
may write there (timeouts, announcement and read-only channels, channel overrides, a closed space).
A refused event of a member is kept as rejected and still counts in the version vector. At most 1000
unknown events per author are stored; past that they are not, and that author's version vector on the
old build stops moving. Rotations count against this number. [versioning.md](../versioning.md) also
requires old views to show a placeholder for an unknown kind, so every new or rotated record appears
there as a "message from a newer version" line. A newer build accepts `reach` from every member, also
from one who may not write, and shows nothing. With no users of older builds this is a clean break;
otherwise records need another carrier.

### 7.4 Not a full mesh

R allows 16 circuits per session, counted for both ends, and 200 in total. A member therefore cannot
hold a session to every member. Sessions to members are opened on demand, closed when idle, and group
sync keeps at most 8 member sessions at once (proposed).

### 7.5 Mail part of a record, and member keys

`ReachBody` (kind 14) gains the way letters reach the author. Its limit stays **1152** bytes.

```
  repeated ReachAnchor anchors = 5;  // ≤ 2, different nodes
  ReachQueue space_queue = 6;        // the author's queue for this space
  bytes seal_key = 7;                // X25519 key, 32 bytes
message ReachAnchor { bytes node = 1; bytes hs = 2; bytes card = 3; }       // 32, 32 and <= 1536 bytes
message ReachQueue  { bytes anchor = 1; bytes queue = 2; uint64 not_after = 3; }
```

Each part may be absent; a record without them reads as before. A record is refused when it is above
1152 bytes, has more than 2 anchors or the same twice, a node or key of a wrong length, a queue that is
not 16 bytes, has no end or lies on a node that is not among the anchors, or a sealing key that is not
32 bytes. The queue has the same ID on both anchors.

**Cards of the anchors** (2026-12-05). `card` is optional: the signed public node card of the anchor.
The bound of a body grows from 1152 to **4232** bytes: 1152 without the cards, which add the rest; a
card above 1536 bytes refuses the record. The log checks lengths only. A reader takes the card when it
holds none for the anchor, and only if its signature and term hold, its node ID and handshake key are
those of the `ReachAnchor`, its scope is public, its role server and it keeps mail; else the card is
dropped and the record stays. The author writes the record again when a card in it ends within 48 h and
it holds another one, or gains a card the record lacks, at most once in 6 h in a space.

**Member keys** (group log kind **18**, body `MemberKeysBody { bytes kem = 1; }`) carries the author's
ML-KEM-768 encapsulation key, exactly **1184** bytes; it does not fit a reach record. It is signed like
every event, every member may write it, an empty body withdraws it, the latest one of an author counts
and the body of every older one is stripped; bounds and the taking of a stripped copy's full one are
those of kind 14. An older build keeps and forwards it as an unknown kind.

**A record of mail alone.** A member without a way (a node with a listener) leaves `card`, `secret`
and `relay` out and names `anchors`, `space_queue` and `seal_key`, all three; `not_after` is that of the
queue. A record with a part of a way, or without a way and without all of its mail, is refused.

## 8. Security considerations

### 8.1 What the operator of R learns

R authenticates both ends, so it sees: the node ID, device and IP address of every registrant and
requester; how many IDs a node registers (roughly contacts + spaces + invitations); and for every
circuit **who called whom**, when, how long and how many bytes. Rendezvous IDs hide the target from
strangers, not from R. Without hole punching (the desktop has none) all traffic between two reach-only
nodes stays on R, so R sees the contact graph of its clients with volumes, and the clusters that
spaces form. This is the residual risk of [security.md](../security.md) §4 item 8, made the normal
case; SECURITY.md must say so. Contents stay end-to-end protected: R cannot read or take over a
circuit (XK to the card's key).

Mitigation without a wire change (proposed, optional): pad the registered set with random IDs up to
16, 32, 64, 128 or 256, which hides the count at the price of slots.

### 8.2 What the holder of a link learns

The node ID, account key, device key, handshake key and (with W2) the entry nodes. **No IP address**,
given §5 (no `want_addr`). While the link is valid the holder can test whether the node is online
(CONNECTED or the uniform refusal). After revocation the INCOMING check of §5 gives the uniform
refusal at once.

### 8.3 Threats

| ID | Severity | Threat | Answer |
|---|---|---|---|
| T1 | High | R keeps, for one rendezvous ID, every node that registered it and routes to the first. Anyone else who holds the secret (another holder of a multi-use link, another member who knows `S_g`) can register it under its own node, today's or tomorrow's ahead of the owner: calls to the victim fail, and `INCOMING.source` tells the squatter **the node ID of whoever tries to reach the victim**. The handshake inside fails (XK), so nothing else leaks | W3, fail closed at relays without it. Personal passes are held by one party only and are not affected |
| T2 | High | A holder of a link opens many circuits and fills the target's 16 slots at R, so nobody else reaches it | per rendezvous ID limit at the node (§5), which also keeps at most 2 live circuits per caller and 64 in all on one invitation; at R, 2 circuits per (requester, target). **Residual:** node IDs are free, so a limit per requester alone does not stop it; revoking the link does |
| T3 | Medium | A revoked or removed holder keeps learning presence for up to 48 h, because R holds the registration | INCOMING check (§5) |
| T4 | Medium | The IP address of a reach-only node reaches the holder of a posted link through PEER_ADDR | no `want_addr` on invitation and group IDs (§5) |
| T5 | Medium | A removed member keeps `S_g` of the others | membership check at admission and immediate rotation (§7.2); the secret alone admits nobody |
| T6 | Medium | A node anyone can call because it knows its node ID: presence oracle and a handshake with a stranger. Today's reach-only desktop is listed at R | flag `unlisted` and hidden responder (§2) |
| T7 | Low | A peer plants a reach secret to redirect or break calls to another device | grants are bound to the authenticated device of the session (§4) |
| T8 | Low | Registration or call flood on R | existing limits: 256 IDs per node, 16 circuits per session, 32 per source IP, 200 in total; uniform refusals. Sybil nodes each get 256 IDs: memory only, no new amplification |
| T9 | High | `via` in a link or a member record sends dialers, also automatic sync, to a "relay" of the writer, which learns their IP | `via` never opens a connection by itself (§5.1) |
| T10 | High | Anyone with a posted link redeems it, gets a personal pass, then asks for address exchange and gets the IP | no address exchange before the user accepts (§5) |
| T11 | High | A grant on a group-pass session gives a member a personal way in that survives removal | no grants on group-pass sessions (§4) |
| T12 | High | Free identities drain the standing link and push real contacts out of the 128 secrets | redeemers not yet accepted come last, are capped, rate limited and expire (§4, §5) |
| T13 | High | Membership churn makes rotations until the node's 256 IDs at R are full; R then refuses new ones | daily budget and late registration of tomorrow (§5) |
| T14 | High | A group file export carries every member's secret and node ID, possibly without a password | export and import skip `reach` (§6) |

### 8.4 Linking contacts

- One secret **per node** (rejected): every contact computes the same IDs, can follow the node for
  every day to come, can squat them, and one contact cannot be removed alone.
- One secret **per contact** (chosen): contacts cannot tie their IDs together and one can be revoked
  alone. They all see the same node ID in the card, so this protects the revocation and R-side
  separation, not the identity among contacts.
- The standing link and `S_g` are shared by design; T1 and T5 apply to them.
- Alternative for spaces without a shared secret: a pair key `X25519(hs_a, hs_b)`. No secret in the
  log and no squatting by third members, but one registration per distinct co-member, which hits the
  limit of 128 in the first large space.

### 8.5 AD20 and hidden nodes

For a stranger a reach-only node stays indistinguishable from an absent one: it is unlisted, R answers
every failure with the uniform delayed refusal, and W3 adds a condition that only narrows who is
connected. A prober needs a live rendezvous ID (and with W3 the node ID too).

## 9. Limits that bound this design

| Limit | Value | Consequence |
|---|---|---|
| Rendezvous IDs per node at R | 256 = 128 secrets | contacts + spaces + invitations per client |
| Circuits per session at R (both ends count) | 16 | simultaneous reach-only peers of one client |
| Circuits at R in total | 200 | about 200 live pairs per entry node |
| Per peer at R | 50 Mbit/s, 16 GiB a day; 4 GiB per circuit | video and files between reach-only nodes |
