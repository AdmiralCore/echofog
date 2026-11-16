# Whisper in a voice room (vwhisper)

Status: **application-layer format, version 1, draft for review** (MSG-VWHISPER-1, specification only; no
code exists). A whisper is audio that one member of a call sends to **one other member** of the same
call, so that nobody else in the room hears it and **nobody else can decrypt it, even a member that
carries the packets**. The room is built from trees and bridges (services.md §9): a packet may cross
other members on its way, so "the others are not sent the packet" is not enough. This document makes it
"the others cannot open it".

It adds no frame, no proto field and no datagram number to the wire. Its control messages ride in the
channel of [call-events.md](call-events.md); its audio is sealed with its own key **inside** whatever
carries it. The open points that need the TEO's decision are in §12.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted as
described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. What a whisper is, and is not

- **One whisperer, one target, one call.** Whisper audio goes from the whisperer to the target. It has
  no second listener. A whisper to "a few people" is several whispers, each with its own key, each
  counted against the limits of §8.
- **It is audio of the call, not a message.** It is never written to the conversation log (`convlog`),
  never to a history, feed or search, and is not kept after it plays (call-events.md §7). Nothing of it is
  recorded by the node.
- **The public microphone is silent while it lasts.** The whisperer's node stops sending the room
  stream for the whole whisper; the others hear a member who is not speaking. This is a rule of the
  sending node and is **not** a security boundary: a modified whisperer that keeps the room stream open
  only exposes itself (§9, T-12).
- **The moderator hears nothing more than anyone.** The right `Manage` and the coordinator's role give
  no key and no copy of one (§6, §9 T-5).
- **Not in the first version** (§11): a whisper to several at once, a reply that opens by itself, a
  delivery receipt, whisper in a stream's chat, a whisper that survives a call restart.

## 2. Terms

| Term | Meaning |
|---|---|
| whisperer / target | the sender and the one receiver of one whisper; both are members **in the call** (announced, services.md §9.4 / call-events.md §2) and seated in the newest manifest the node knows |
| `wid` | 8 random bytes naming one whisper (one press), chosen by the whisperer |
| `kx` | the target's X25519 key exchange key **for this call**, carried in its signed join and kept by the call layer (the same key the coordinator seals media keys to: `internal/services/call/mediakey.go`; v2: services.md §9.1 join) |
| `sk` | the whisperer's per-call Ed25519 media signing key, announced in its signed join (services.md §9.1, §9.3) |
| `K` | the **pair key**: 32 random bytes drawn by the whisperer for one `wid` |
| key epoch | the media key epoch of the call at the moment the whisper starts (v1 layer: `keyEpoch`; v2: the epoch of §9.3) |
| unit | one sealed whisper audio frame (§5) |
| receiver | the node that acts on a message or unit; **the receiver is the judge** of every limit (call-events.md §3.1) |

## 3. The pair key: where it comes from

The pair key is made the way the call's media key is handed out (`mediakey.go`): sealed to the member's
call key exchange key, bound to the call, the member and the epoch. Differences: the **whisperer**
draws it, and it goes to **one** member.

```
K        = random(32)                                      # crypto/rand, one per wid, never reused
eph      = fresh X25519 key pair                            # one per offer
shared   = X25519(eph_priv, target_kx)
seal_key = HKDF-SHA256(ikm = shared, salt = empty,
             info = "echofog/vwhisper/seal" ‖ u16(len(call_id)) ‖ call_id ‖ whisperer_device(32)
                    ‖ target_device(32) ‖ wid(8) ‖ u64(key_epoch), L = 32)
ct       = AES-256-GCM(seal_key, nonce = 12 random bytes, plaintext = K,
             aad = "echofog/vwhisper/seal" ‖ wid)          # 12 + 32 + 16 = 60 bytes
sig      = Ed25519(sk, "echofog/vwhisper/offer" ‖ u16(len(call_id)) ‖ call_id ‖ wid
             ‖ whisperer_device(32) ‖ target_device(32) ‖ u64(key_epoch) ‖ u64(t) ‖ eph_pub(32) ‖ ct)
```

- `whisperer_device` and `target_device` are the 32-byte **device IDs** the call layer uses for the two
  (on the v1 layer: the call peer ID, services.md §9.4.13). The identity goes into both the key and the
  signature: **a sealed key cannot be redirected to another member** (§9, T-4).
- The pair key is **not derived from the room secret or the media key**, so a member who holds both (every
  member) learns nothing about `K`. It is **not** derived from the long-term identity keys either: there
  is no static DH between two identities, so a later theft of an identity key opens no past whisper
  (forward secrecy comes from `eph`, which is destroyed after sealing, and from the call kx key, which
  lives for one call).
- The target verifies `sig` against the whisperer's `sk` **from the signed join or manifest of this call**
  it already holds. A whisperer whose `sk` it does not hold is not a whisperer: the offer is dropped. The
  signature covers the target, so an offer cannot be replayed to a different member (T-4) and an
  insider who is not the whisperer cannot make one in its name (T-3).
- From `K` each side derives the unit key. One direction only (whisperer → target):

```
k_unit = HKDF-SHA256(ikm = K, salt = empty,
           info = "echofog/vwhisper/unit" ‖ u16(len(call_id)) ‖ call_id ‖ whisperer_device(32)
                  ‖ target_device(32) ‖ wid(8), L = 32)
```

A reply whisper is another whisper by the other member, with its own `wid` and `K`. There is no shared
key for the two directions, so there is no direction confusion.

## 4. Messages

The two control kinds travel as call-events do (call-events.md §1): a chat/2 personal message to the
**target only**, `metadata` = `fogcall2:` + one JSON object, at most 1024 bytes. They are **not** sent to
the room, to the coordinator or to a moderator. chat/2 has sealed and authenticated them for the target,
so the sender is an authenticated account.

| Kind | Payload `e` | Size | Meaning |
|---|---|---|---|
| `whkey` | `w` 16 hex (`wid`), `ep` key epoch (number), `t` ms of the whisperer's corrected clock, `d` target device (64 hex), `kx` base64url of `eph_pub` (32 bytes), `ct` base64url (60 bytes), `sg` base64url (64 bytes) | 1024 (about 460 is used) | starts one whisper: carries `K` sealed to the target |
| `whend` | `w` 16 hex | 1024 | the whisperer released the key; the target stops and clears the marker. It is an optimisation: with no `whend` the whisper ends by silence (§7) or by the time limit (§8) |

- Members are read by their **exact key** from a map, as call-events.md §1 requires.
- `whkey` and `whend` are rows of the call-events registry (§3 there): **never in the log**, who =
  `member`, switch = `whisper` (§10), screen event = `callwhisper` (§7). The registry gets the rows when the
  code lands; this document is their definition.
- A member of the call announces that it can receive whisper with `"wv":1` in its `alive`/`call` (the
  registry's member list gets `wv`, a number). A whisperer MUST NOT offer to a target that did not
  announce `wv` ≥ 1. An old client ignores `wv`, `whkey` and `whend` (call-events.md §1: unknown kinds are
  ignored whole) and shows nothing; the whisperer's screen shows "this member cannot hear whispers".

## 5. The unit

Whisper audio is one **unit** per audio frame (20 ms Opus frame):

```
wid(8) ‖ seq(u32) ‖ sealed
sealed = AES-256-GCM(k_unit, nonce = 0x00000000 ‖ seq(u32) ‖ 0x00000000,
           plaintext = len(u8) ‖ opus(len ≤ 120) ‖ zero padding to 121 bytes,
           aad = "echofog/vwhisper/unit" ‖ wid ‖ seq(u32))          # 121 + 16 = 137 bytes
unit   = 8 + 4 + 137 = 149 bytes, always
```

- **Fixed size.** Every unit is 149 bytes whatever the speech is, so a carrier on the way sees neither
  loudness nor silence (T-9). A frame longer than 120 bytes is re-encoded at a lower bitrate; the
  encoder's bitrate for a whisper is set for ≤ 100 bytes.
- **The nonce never repeats.** `K` is new for each `wid`, so `k_unit` is new, and `seq` starts at 0 and
  never wraps inside one whisper: the limit of §8 (60 s, at most 60 units/s) is far below 2³².
- **No second signature.** Only the whisperer and the target know `K`; the target has already verified
  who made the offer. A unit that opens under `k_unit` is, for the target, the whisperer's.
- **Replay.** The target keeps, per `wid`, the highest `seq` seen and a 64-unit bitmap; a unit at or below
  the window or already marked is dropped. A `wid` it has seen (accepted or not) in this call is **never
  accepted again** (the seen-set of §8).

### 5.1 How the unit travels (the layering the TEO decides, §12 Q1)

The unit is **self-protecting**: whoever carries it sees 149 opaque bytes. It is carried in one of two
ways, and a conforming node supports the first where a pair session exists:

1. **Unicast on the pair's end-to-end session**, as an application datagram of the call
   (`CALL_AUDIO`-class, a `kind` outside the media kinds; no number is assigned here). It touches no
   relay of the call tree and no bridge: only relay/2 circuits, which already see ciphertext only.
2. **Through the call's media path**, when no pair session exists (the tree or a bridge slot carries
   the packet): the unit rides as the payload of an ordinary call media unit whose header names the
   whisperer's whisper stream; the outer sender-key seal of services.md §9.2 is applied as for any
   media, and **every member on the path can open the outer seal and none can open the unit**.
   A carrier forwards by the target named in the outer envelope; it forwards no unit to a subtree that
   does not lead to the target.

In **both** ways the target opens the unit by §5 only. A node that is not the target and receives one
(it is a relay, or it is wrongly sent one) drops it after forwarding, never plays it and never keeps it.

## 6. Who may hear, and who may not

- **The target** only. The pair key is sealed to the target's kx for this call and to nobody else.
- **A moderator, the starter, the coordinator, the owner of the group:** nothing. There is no escrow, no
  second recipient and no admin copy of `K`. The coordinator's media keys (services.md §9.3, §9.4.9) do
  not open a whisper (T-5). The right `Manage` lets a moderator **turn whisper off for the room** (§10),
  remove a member from the call (which cuts any whisper to or from them, §7), and nothing else.
- **A member the target blocked** may not whisper to it: the target drops the offer (receiver judges).
- **A member muted by a moderator** may not whisper: the room mute is a right to speak, and the target
  applies its own copy of the rights (call-events.md §3.1 item 3).

## 7. The target's side, and the marker

When the target accepts a `whkey` (the steps of §8, in order) it:

1. opens `ct`, derives `k_unit`, and records the whisper by `wid` in memory only;
2. gives its screen one event `callwhisper` with `group`, `room`, `callId`, `from` (the whisperer's node
   ID), `phase` = `start`; the screen shows the marker "whispers to you" on the whisperer's avatar and
   plays the whisper slightly "closer" (a local gain and a short filter; **nothing of it is on the wire**);
3. plays the units as they open, in order, with its normal jitter buffer;
4. gives `callwhisper` `phase` = `end` on `whend`, on **no unit for 2 s** (its own clock), at the time
   limit of §8, when the whisperer leaves the call or is removed, and when the target's own call ends.

The marker is shown **only to the target**: the room's other members get no event (T-9 shows what the
room can nevertheless see).

**When the state changes** (the whisper ends at once, and the whisperer's node drops any pending offer):

| Change | Effect |
|---|---|
| the whisperer or the target leaves, is kicked, times out, or rejoins (a new `join_salt`/`gen`) | the whisper ends; a new press makes a new `wid` and a new `K` |
| the coordinator changes (takeover) | no effect on a whisper that has a pair session; a whisper carried by the media path (§5.1 way 2) is kept while the target's seat stays in the newest manifest |
| the key epoch changes for a reason that is a **third** member (join, leave, kick of someone else) | **none**: `K` does not depend on the room's keys. The key epoch in `whkey` is a binding, not a lifetime |
| the key epoch changes because the target or the whisperer is removed | ends (the first row) |
| a member is moved to another bridge slot or tree position | none for way 1; for way 2 the path is rebuilt by the call layer |
| both are in the call but the target's seat is not in the newest manifest the whisperer knows | the whisperer checks **once per second** and ends the whisper; it does not send to an unseated peer |

## 8. Limits, and the receiver is the judge

Every limit is counted by the **target**, from its own clock (AD13: injected clock; jitter ±20 % on any
periodic timer of its own). The whisperer applies the same limits to itself to avoid being dropped, but
a modified whisperer can only waste the target's CPU up to the limits below. A message or unit that
fails any step is **dropped without an answer** (AD20: no code, no delay difference, no event; the
whisperer cannot learn which step failed).

In order, for a `whkey`:

1. a `fogcall2:` message of at most 1024 bytes, a JSON object, `v` = 1, `k` = `whkey`;
2. the sender is an authenticated account, a member of the group, not blocked, with the right to speak
   in the room, **not muted by a moderator**, and **announced in the call** (call-events.md §3.1);
3. the call `c` is the call this node is in, and the room's switch `whisper` is on (§10);
4. `d` equals this node's device ID for the call; `ep` is the key epoch this node knows **or the one
   before** (a late `whkey` across a rotation); `t` is within **±30 s** of the corrected clock
   (services.md §9.1); `w` is 16 hex, and **not in the seen-set**;
5. the signature verifies against the whisperer's `sk` from its signed join, and the seal opens;
6. the **rate**: at most **1 whisper start per 5 s per whisperer per room**, and at most **180 s of
   whisper time per whisperer per room in any 10 minutes** (the target adds the time of each whisper it
   played);
7. the **concurrency and memory**: at most **2 whispers playing at once** to this target; per call at most
   **8 active whisper records** and **256 seen `wid`s**, each forgotten after 5 minutes. When a part is
   full of live entries, the new message is dropped and no counter grows.

Per whisper: **at most 60 s** from the `whkey` (by the target's clock, not the whisperer's), **at most 60
units per second** (nominal 50; the excess is dropped, not queued), at most **4 unopened units buffered**
per whisper. Units with no accepted `whkey`, or after the end, are dropped with **no memory held** for
them. A target that is **not** in a call, or is in a call the message does not name, drops everything.

The whisperer's own rules: no whisper to oneself; no more than the limits above; stop at 60 s even if
the key is still held (the screen shows the limit); the public microphone comes back **at once** when the
whisper ends for any reason, locally, with no message.

## 9. Threats

Written to the pattern of `echofog-security-review`: scope, boundaries, assets, then one abuse case per
boundary. Full table:

**Scope.** Two members' sealed pair key, the control kinds `whkey`/`whend`, the 149-byte unit, the target's
marker, the limits. **Boundaries crossed:** a member's node → chat/2 session to the target (E2E);
member → call media path (tree, bridge, relay/2); the call layer's rights and switches; the screen bus.
**Assets:** what is said in a whisper; who whispers to whom and when; the target's trust in the marker.

| # | Adversary | Abuse case | Why it fails (or the residue) | Test |
|---|---|---|---|---|
| T-1 | A **relay** member on the tree or bridge that carries the unit | collects units, tries every key it holds (epoch key, `k_sender`, media key) | the unit is sealed under `k_unit` derived from `K`, which only the whisperer and the target hold; the relay's keys are unrelated (§3). **Residue:** it sees that a 149-byte unit passed, its timing and the stream's origin (T-9) | R1 |
| T-2 | **Replay** of a captured offer or units | resend `whkey` later or to the same target; resend units | `w` is in the seen-set (never accepted twice); `t` ±30 s; unit window by `seq`; after the whisper's end or 60 s no state accepts a unit | R4, R5 |
| T-3 | **Insider forges an offer** in the whisperer's name | any member sends `whkey` with `From` = victim | `sig` is by the victim's `sk`, which the insider does not hold; the chat/2 sender must equal the whisperer too. A forged offer is dropped silently | R6 |
| T-4 | **Redirect** the target: replay the whisperer's genuine offer to another member, or swap the target device | forward a captured `whkey` to member C | the sealed key is for the target's kx; C cannot open it; `d` and both device IDs are in the signature and in the HKDF info, so C's node drops it at step 4 and 5 | R7 |
| T-5 | A **moderator, starter or coordinator** tries to listen | asks for `K`; reads whisper messages; changes the room's switch mid-whisper | there is no message that carries `K` to anyone but the target; the offer goes to the target only, not through the coordinator (§4); `rcfg whisper:false` only **stops** whispers. Rights are read at every use | R3, R9 |
| T-6 | **Resource exhaustion** by a modified whisperer | `whkey` ×1000/s, units at 10× | step 6–7 and per-unit limits: counters bounded (8 active, 256 seen); excess dropped; no allocation before the signature check except the fixed counters; memory is flat | R10 |
| T-7 | **Slowloris on the decoder** | a huge `ct` or a long JSON | 1024-byte cut before parsing (call-events.md §1); the fixed lengths of `kx`/`ct`/`sg` are checked **before** any DH | R11 |
| T-8 | **Pair key reuse or nonce reuse** | a client reuses `K` for several whispers | `k_unit` includes `wid`; the receiver refuses a repeated `wid`; the code draws `K` from `crypto/rand` per press; the test checks two presses give two keys | R8 |
| T-9 | A passive **carrier / room observer** (metadata) | learns who whispers, when, how long | **Way 1** (§5.1): only the target's session carrier sees it, and a relay/2 circuit sees ciphertext. **Way 2:** members on the path see "A sends a 149-byte unit toward B at 50 per second" — the **fact, the pair and the duration** leak to them; the content does not. Fixed size hides loudness and pauses. A **room member** also sees that A's public stream is silent while it is a whisper (T-12). Neither is solved here; the doc states them rather than claims "the room cannot tell" | R12 |
| T-10 | **Marker abuse**: make the target show "whispers" for a non-whisper, or hide it | a modified client plays whisper audio with no marker; or fakes `callwhisper` | the marker is produced by the **target's own node** only when it has accepted a `whkey` (§7); no event arrives from the wire as `callwhisper`; a frame with no accepted `whkey` plays nothing, so there is no unmarked whisper to a good client | R13 |
| T-11 | **Harassment** by whisper | repeated whispers to one member | limits of §8 step 6; the target's block (§6) and the room switch (§10); the screen offers "block whispers from X" on the marker | R10 |
| T-12 | A modified **whisperer keeps the room stream open** or sends the same audio to the room | the "microphone silent" is client behaviour | it harms only the whisperer; the receiver cannot enforce what a sender transmits to others. Stated as non-guarantee; the UI says "the room mic is paused", not "the room cannot hear you" | — |
| T-13 | **Downgrade** | a node of an old version in the call; an attacker removes `wv` | no fallback: no `wv` → no whisper; there is no weaker mode that skips the pair key. A whisper is never sent as plain room audio addressed to a member | R14 |
| T-14 | **Wrong-call / cross-room** | an offer with another call or room id | `call_id` is in `aad`-bound HKDF info and the signature; step 3 checks the call `c` | R15 |
| T-15 | A **compromised later identity key or device** | steals keys after the call | no static DH is used; `eph` is destroyed after sealing; `K` is not stored; a past whisper is not decryptable (the loss of a *current* call kx key leaks only whispers of the calls that kx lived in). **Residue:** the target's device that plays a whisper can record it; out of scope | — |
| T-16 | **Logs and screen** | `K`, `wid`, node IDs, text in logs or in the history | `K`, `k_unit`, `eph` are wiped after use (zero the bytes); the logs name the kind and a short call tag only (call-events.md §7); the screen event holds no key | R16 |

**Residual risk.** (1) T-9 timing/pair/duration on way 2; the recommendation is way 1 wherever a pair
session exists and to say so in the UI help. (2) T-12. (3) The target is the judge of its own limits, so a
target that is modified can accept more; that harms only itself. (4) A whisper is **not** deniable or
unrecordable by the target.

## 10. The room switch and the registry

- The type name is **`whisper`**. It is a room switch of call-events.md §5: **on** unless a moderator sets
  `{"whisper": false}` with `rcfg`. A receiver applies it **now**: a whisper that is playing when the
  switch goes off **ends at once**; offers after it are dropped (step 3).
- The room's late-entry rule of call-events.md §5.1 applies unchanged (the gap is one `alive`, and no
  access is gained by it: the switch decides only whether a whisper is accepted).
- The names `door` and `knock` stay reserved; `whisper` is **not** reserved and is not the door.
- A **group's** setting may turn whisper off for every room by the room's default; that is a policy of
  MSG-MOD and is not defined here.

## 11. Not in this version

A whisper to several targets in one press; a delivery receipt or "heard" mark (it would give a refusal
oracle, AD20; the whisperer's screen shows only "pressing"); a reply that opens a whisper by itself;
text whisper; whisper in a stream's chat; recalling a whisper; moderator tools to **read** whispers (none
will exist); a durable whisper between calls.

## 12. Open points for the TEO

| Q | Point | Recommendation |
|---|---|---|
| Q1 | The carrier of the unit: a datagram kind of the call, and whether the media path may carry it (way 2), or only the pair session (way 1) | way 1 only in 0.3.x where the pair session exists; way 2 later, behind the rule that the outer header names the target. Needs a number in `registries.md` §2 (not assigned here) |
| Q2 | The 0.3.x layer is the v1 call layer: a pair session may not exist there for every pair | bind the control kinds to the signal sealing of `signalseal.go` and carry the unit as a sealed call signal of the pair; same inner format, same limits |
| Q3 | `wv` in `alive`: one more member of the registry's member list | add `wv` (number) to call-events.md §1 with the rows of `whkey`/`whend`/`callwhisper` |
| Q4 | "Slightly closer" is a local effect | confirmed local: no wire field |

## 13. The tests this document needs

Listed in `reports/MSG-VWHISPER-1-spec.md` §4 as R1–R16 (red first, one per row of §9), plus the vectors
of §5 (seal, signature, unit; to be generated when the code lands, as `vectors/vwhisper.json`).
