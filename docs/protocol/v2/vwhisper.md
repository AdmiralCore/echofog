# Whisper in a voice room (vwhisper)

Status: **application-layer format, version 1, draft for review, revision 3** (MSG-VWHISPER-1, specification only;
no code exists). A whisper is audio that one member of a call sends to **one other member** of the same call, so
that nobody else in the room hears it and **nobody else can decrypt it, even a member that carries packets**.
The room is built from trees and bridges (services.md §9): media packets may cross other members. A whisper
therefore does **not** ride the room's media path at all (§5), and is sealed with its own key besides (§3), so a
misrouted packet is still useless.

It adds **one datagram type** to the registry (`CALL_WHISPER`, §5; the number is proposed, the TEO assigns it),
**two members** to the call-events announcement (`wv`, `wk`, §4), one room switch (`whisper`, §10), one screen
event (`callwhisper`, §7) and one **role of the local media bridge** between the page and the core (§7.3). It adds
no frame, no proto field and no media kind. **A whisper follows the same route policy as the call's media**
(`network.call_route`, proxy and anonymous mode: §5.1) and fails closed. Open points: §12.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted as
described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. What a whisper is, and is not

- **One whisperer, one target, one call.** Whisper audio goes from the whisperer to the target. A whisper to
  "a few people" is several whispers, each with its own key, each counted against the limits of §8.
- **It is audio of the call, not a message.** It is never written to the conversation log (`convlog`), a history,
  a feed or a search, and is not kept after it plays (call-events.md §7).
- **It is not a stream.** It never enters `PublishAudio` or the call dispatcher, is never an RTP packet of a
  stream, and so never reaches the REWIND ring or a clip (§7.2). `manager_rewind.go` keeps RTP packets of
  *watched streams* only; this rule keeps whisper out of every such buffer by construction.
- **The public microphone is silent while it lasts, and so is every sign of speech** (§7.1). This is a rule of
  the sending node. It is **not** a security boundary against a modified whisperer, which only exposes itself
  (§9, T-12).
- **The moderator hears nothing more than anyone** (§6, §9 T-5).
- **Not in the first version** (§11): several targets at once, a delivery receipt, a reply that opens by itself,
  a whisper that survives a call restart, a whisper carried by the room's tree or a bridge.

## 2. Terms

| Term | Meaning |
|---|---|
| whisperer / target | the sender and the one receiver of one whisper; both are members **in the call** (announced, call-events.md §2) and seated in the newest manifest the node knows |
| `wid` | 8 random bytes naming one whisper (one press), chosen by the whisperer |
| `wk` | the target's X25519 **whisper key for this call**: made when the node enters the call, announced by the node **itself** in its own `alive`/`call` (§4), destroyed when it leaves |
| `K` | the **pair key**: 32 random bytes drawn by the whisperer for one `wid` |
| session peer | the authenticated device at the other end of the end-to-end session that carried a datagram (`Peer.Device`, and its account); what the handshake proved, not what a packet says |
| call id | the id of the call this node is in; a node is in at most one call, so a datagram names no call: it is read against the call the node is in |
| key epoch `ep` | the media key epoch of the call at the moment the whisper starts (v1 layer: `keyEpoch`; v2: services.md §9.3). A binding only, not a lifetime |
| unit | one sealed whisper audio frame (§5) |
| receiver | the node that acts on a datagram; **the receiver is the judge** of every limit (call-events.md §3.1) |

## 3. The pair key

The pair key is made the way the call's media key is handed out (`mediakey.go`: sealed to a key of the member's
for this call, bound to the call, the member and the epoch). Differences: the **whisperer** draws it, it goes to
**one** member, and the key it is sealed to is the **target's own** `wk`, announced by the target, not the one
the coordinator holds. (In the v1 layer only the coordinator holds the members' join keys, `memberKX` /
`memberSK`, `manager_signaling.go`, `mediakey.go`; an ordinary member has neither the target's join key nor its
signing key, so those cannot be the source here.)

```
K        = random(32)                                       # crypto/rand, one per wid, never reused
eph      = fresh X25519 key pair                             # one per whisper
shared   = X25519(eph_priv, target_wk)
seal_key = HKDF-SHA256(ikm = shared, salt = empty,
             info = "echofog/vwhisper/seal" ‖ u16(len(call_id)) ‖ call_id ‖ whisperer_device(32)
                    ‖ target_device(32) ‖ target_wk(32) ‖ wid(8) ‖ u64(ep), L = 32)
ct       = AES-256-GCM(seal_key, nonce = 12 random bytes, plaintext = K,
             aad = "echofog/vwhisper/seal" ‖ wid ‖ u64(ep) ‖ u64(t))              # 32 + 16 = 48 bytes
k_unit   = HKDF-SHA256(ikm = K, salt = empty,
             info = "echofog/vwhisper/unit" ‖ u16(len(call_id)) ‖ call_id ‖ whisperer_device(32)
                    ‖ target_device(32) ‖ wid(8), L = 32)
```

- `whisperer_device` and `target_device` are the **device IDs of the session** that carries the datagram (on the
  v1 layer: the call peer ID, services.md §9.4.13). Both sides know them from the handshake, not from a field in
  the datagram. They are in the key: **a sealed key cannot be redirected to another member** (§9, T-4).
- **No signature.** The offer is authenticated by the session it arrives on: the end-to-end session proved who the
  peer is (`Peer.Device`) and its AEAD protects every datagram. The inner layer of this section gives
  **confidentiality** against anyone who sees a copy of the packet; it is not a second authentication. A third
  member can neither send a datagram "from" the whisperer (it is not the session's peer) nor open the offer.
- The pair key is **not derived from the room secret or the media key** (every member holds those), and **not from
  a static key of an identity**: there is no static DH between two identities, so a later theft of an identity key
  opens no past whisper. Forward secrecy comes from `eph` (destroyed once the offer is sealed), from `wk` living
  for one call, and from `K` being used for one whisper only.
- `K` is never derived from the **composition of the room**, so **a change of members does not rotate it**: a third
  member who joins or leaves never has `K`, and the call's own epoch change is therefore not a reason to rotate
  (§7 table). This is the one place this design differs from the wish "rotation like the call key": the rotation
  is **per whisper** (a new `K` for every press, at most 60 s old), which is stronger than rotating on membership
  and needs no coordinator. Decided here on purpose; recorded for `decisions.md` in the report.
- A reply whisper is another whisper by the other member with its own `wid`, `K` and `eph`: no shared key for
  two directions.
- `wk` changes when a node restarts or re-enters the call. A whisperer reads `wk` from the **most recent**
  `alive`/`call` of the target it has seen; a datagram sealed to an older `wk` fails to open and is dropped
  silently (§8). The target drops pending state when its `wk` changes.

## 4. What is announced: `wv` and `wk`

The call announcement (call-events.md §1) gets two optional top-level members, read from a map by their exact
key (call-events.md §1 rule on case):

| Member | Type | Meaning |
|---|---|---|
| `wv` | number | the version of whisper the member can receive, `1`; absent: it cannot |
| `wk` | string | base64url (no padding, 43 characters) of its per-call X25519 whisper key; present with `wv` |

- They ride in `call` and `alive`, which chat/2 has already sealed and authenticated to the sender's account;
  the **coordinator cannot set them for another member**, and a member's `wk` is only ever taken from that
  member's own authenticated announcement (never from a manifest the coordinator signs).
- **Which `wk` is current.** A member may announce several times (`alive` every 45 s) and announcements can arrive
  out of order. A receiver keeps, per member, the `wk` of the announcement with the **greatest sender timestamp** of
  the chat/2 message (the timestamp the session authenticated), never the latest to arrive: an old `alive` that is
  delivered late does not roll `wk` back. A different `wk` with a newer timestamp replaces it and drops any pending
  whisper state built on the old one.
- **`wv` is announced only when the node can really do it** (§7.3): the local media bridge has negotiated the
  whisper role and the core can send and receive `CALL_WHISPER` under the route policy (§5.1). A node that cannot
  (older build, bridge without the role, a mode in which §5.1 forbids the path) announces neither `wv` nor `wk`.
- A whisperer MUST NOT offer to a target that announced no `wv` ≥ 1 or no valid `wk` (43 characters that decode to
  32 bytes). An old client ignores `wv` and `wk` (call-events.md §1: unknown members are ignored); it shows
  nothing and nothing of the whisperer's changes: the whisperer's screen says "this member cannot hear whispers",
  and the room microphone is **not** muted for it (§7.1).
- No other call-events kind is added: the control of a whisper is in the datagram of §5, not in `fogcall2:`
  messages. (An earlier draft used chat/2 messages `whkey`/`whend`; they are dropped, §12.)

Registry rows (call-events.md §3 needs every field; a type has nothing else):

| Field | `whisper` |
|---|---|
| kind | none on the chat/2 channel (the whisper is a datagram, §5); the **switch** is named `whisper` |
| decoder | `wv` number 1; `wk` 43 characters base64url of 32 bytes; anything else: the members are ignored, the rest of the announcement is read as before |
| size | the members add 55 bytes at most to an announcement (limit 1024 unchanged) |
| rate | not an event: the datagrams are counted in §8 |
| who | `member` (the receiver also applies §6) |
| switch | `whisper` (§10) |
| never in the log | set |
| screen event | `callwhisper` (§7) |

## 5. The datagram, and the only path

A whisper travels as an application datagram of type **`CALL_WHISPER`** (proposed `0x14` in `registries.md`
§2's datagram table, next to `CALL_AUTH` 0x13; unassigned until the TEO decides) on the **end-to-end session
between the two devices**, on a path kind the **call route policy** allows (§5.1).

**One path.** There is no whisper through the call's tree, a bridge slot, or any member that is not the target.
If the press finds no usable session to the target, the node may open one **only where §5.1 says so**; if no
session is up within **3 s**, or §5.1 forbids opening one, the press ends with "cannot whisper now" and the
public microphone is **not** touched (§7.1). A datagram never dials by itself (as for exit/2 and call
datagrams). A target that cannot be reached (strict NAT and no relay, a hidden node with no card) cannot be
whispered to: the screen says so.

### 5.1 The route policy, proxy and anonymous mode (fail closed)

The call's media already obeys `network.call_route` (`auto` | `direct` | `relay`, `internal/v2/call/route`) and
the proxy and anonymous modes (`internal/v2/node/egress.go`, `pkg/api/node/anonymous.go`,
`internal/network/dialonly.go`). A whisper is audio of the call and **MUST follow the same rules, never a looser
one**. In the code the two sides are the ones media uses:

- **Send** goes through the same call transport as media (`callnet`, `route.Send(route, link, typ, payload)`):
  the path kind is `route.Choose(call_route, link.PathKinds())`; with no kind the policy allows there is **no
  fallback to another kind**; the datagram is not sent and the press ends (as `ErrNoPath` does for media).
  `call_route = relay`: only a relay circuit carries a whisper, never a direct path. `call_route = direct`: only a
  direct path.
- **Receive** is read by the same `Deliver` of the call transport, which looks at the **path kind the datagram
  arrived on** (`Inbound.Path`): a `CALL_WHISPER` that arrived on a kind the route forbids (`call_route = relay`
  accepts nothing from a direct path) is dropped **before** step 1 of §8. The port that receives datagrams
  (`startCallMedia`) lists `CALL_WHISPER` beside `CALL_AUDIO`, `CALL_VIDEO`, `CALL_AUTH`.
- **Opening a session for a whisper** goes through the same facility the call layer uses to link to a member
  (`Links`, never a dial of its own), so every dial rule of the node applies to it. It is allowed **only** when:
  the node is **not** behind a proxy (`Egress` active: Tor or a SOCKS5 proxy; in that mode the node opens no
  direct socket and no UDP carrier) **and** not in anonymous mode (`network.anonymous` = `tor` or `relay`;
  `dialonly` allows only the user's own relay) **and** `call_route` is `auto` or `direct`. In `relay`, in a
  proxy and in anonymous mode a whisper is possible **only over a session that already exists** and whose path
  kind the route allows; otherwise "cannot whisper now". No whisper ever causes a dial those modes would
  refuse; the test is that no dial is called (R31).
- **What a new session shows.** In `auto` or `direct` a session newly opened between two members that are not
  neighbours in the call tree shows each its address (and a hole punch, if one is used) and is a new connection
  visible to the network. That is what choosing `auto`/`direct` already means for the call's own links, and it is
  written in the screen's help for the whisper; it is **not** done in the modes above.

Every `CALL_WHISPER` payload is **exactly 150 bytes**, so an observer of the session's carrier cannot tell an offer
from a unit or speech from silence:

```
kind(u8) ‖ body(149)
kind 1 offer: wid(8) ‖ ep(u64) ‖ t(u64) ‖ eph_pub(32) ‖ nonce(12) ‖ ct(48) ‖ zero(33)
kind 2 unit : wid(8) ‖ seq(u32) ‖ sealed(137)
sealed = AES-256-GCM(k_unit, nonce = 0x00000000 ‖ seq(u32) ‖ 0x00000000,
           plaintext(121) = len(u8) ‖ opus(len) ‖ zero padding,
           aad = "echofog/vwhisper/unit" ‖ wid ‖ seq(u32))
```

- **`t`** is the whisperer's corrected clock (services.md §9.1) in milliseconds; `ep` is its key epoch.
- **The unit plaintext.** `len` is 0..120. `len` = 0 is a frame of silence. `len` = **0xFF is the end marker**
  (the whisperer's "released"; the rest is zeros). Any other value above 120, or non-zero padding, makes the
  receiver **drop the unit** (a hidden channel and a sign of a modified sender, N6). The Opus decoder receives
  exactly `len` bytes. An end marker is authenticated by `k_unit` like any unit, so **only the whisperer can end
  a whisper**; there is no separate end message.
- **The nonce never repeats.** `K` is new for each `wid`, so `k_unit` is new, and `seq` starts at 0 and does not
  wrap inside one whisper (60 s at ≤ 60 per second is far below 2³²).
- **Constant cadence.** From the first unit to the end marker the whisperer MUST send **one unit every 20 ms, in
  pauses too (a `len` = 0 frame)**, with no DTX and no skipping. Fixed size alone does not hide loudness; the
  steady rhythm does. The whisperer's jitter: none; the rhythm is the clock's.
- **Offers are repeated.** A datagram is unreliable. The whisperer sends the offer **three times**, at 0, 100 and
  200 ms (the same bytes), and its first unit goes out 60 ms after the first offer, the speech meanwhile held in a
  local buffer (at most 3 frames). A repeated offer with a `wid` the receiver already holds is dropped **before**
  any crypto (§8, step 3); a unit that arrives with no accepted offer is dropped and **nothing is buffered** for
  it (the whisperer repeats the offer, so the cost of a lost one is a few frames).
- **Replay.** The target keeps, per `(session peer, wid)`, the highest `seq` seen and a 64-unit bitmap; they move
  **only after a unit opened** (§8 step 8).
- **Misrouted copies.** A node that is not the target and still receives a `CALL_WHISPER` (a bug, or a relay of
  the circuit) cannot read it (a relay sees the session's seal; a misrouted member sees `ct` sealed to a `wk` it
  does not hold, and units under a key it does not hold) and MUST drop it without forwarding. This is the case the
  inner key exists for.

## 6. Who may hear, and who may not

- **The target** only. `K` is sealed to the target's `wk` and goes to nobody else.
- **A moderator, the starter, the coordinator, the owner of the group:** nothing. There is no escrow, no second
  recipient and no admin copy of `K`. The coordinator's media keys (services.md §9.3, §9.4.9) do not open a
  whisper (T-5), and the coordinator is **not** on the path (§5). The right `Manage` lets a moderator **turn
  whisper off for the room** (§10) and remove a member from the call (which ends any whisper to or from them,
  §7), and nothing else.
- **A member the target blocked** may not whisper to it: the target drops the offer.
- **A member muted by a moderator** may not whisper (it has no right to speak in the room): the target applies its
  own copy of the rights (call-events.md §3.1 item 3).
- **A target that cannot keep the whisper out of a shared screen sound** (§7.2) does not accept it.

## 7. The two ends

### 7.1 The whisperer: the room must hear nothing

The code reads from the behaviour of the desktop, not only from the signals. Verified in
`echofog-desktop-oss/frontend/src/lib/services/call.service.js` and `internal/services/call/manager_media.go`:

- The room sees who speaks from **`vad_state`** (`ActionVADState`, flooded: `signals.go:28`, `manager_media.go:49-56`
  `SetVADState`, which also calls `OnActiveSpeaker` for the node itself). The value is made by **the UI from its
  own copy of the microphone** (`startLevelMonitor` builds `selfAnalyser` from `this.mic`; `sampleLevels`,
  `call.service.js:~402-420`: `talking = !isMicMuted && level > SPEAKING_LEVEL`), **not from the stream that is
  sent**. With the room track disabled (`track.enabled = false`) Web Audio already gives silence to that analyser,
  so the level of "self" is zero; the leak appears whenever the whisper's branch **shares an enabled source with
  the analyser**, or `talking` is computed from an enabled copy. The rule below is therefore about the cause (a
  shared enabled source), and the core's forcing is the safety net for any UI fault.
- Therefore, **from the press to the release (and until the end marker is sent)**:
  1. the UI MUST treat "whispering" as "the microphone is muted" for `talking` (the same branch as `isMicMuted`),
     call `SetVADState(false, 0)` once at the press, and not call it with `true` until the release;
  2. **the core MUST force** the flooded `vad_state` and the `OnActiveSpeaker` callback of this node to
     "not speaking, level 0" while a whisper is active on the node, whatever the UI says (defence against a UI
     fault; the core knows the whisper state);
  3. **the core, not only the UI, keeps the room's sound out.** The only path of the microphone into the room is
     `onBridgeRTP(role = mic)` → `PublishAudio` → `BroadcastLocalAudio` (`manager_media.go`,
     `media/dispatcher.go`). While a whisper is active on the node the core **rewrites every RTP packet of the
     mic role before it is published**: the Opus payload is replaced by the 3-byte Opus **silence frame**
     (`F8 FF FE`) and the RTP header, the sequence and the timestamp are kept. With a constant voice bitrate (the
     UI's answer to the media bridge says `cbr=1` for the microphone) the same silence frame is carried in an Opus
     packet padded (RFC 6716 §3.2.5) to the length of the payload it replaces, so that the packet size does not show
     the whisper; the speaking indicator of item 2 then goes every 500 ms in one size, not at changes. The room therefore hears exactly
     what it hears from an ordinary mute (a browser keeps sending silent frames at about 50 per second when a
     track is disabled; "no unit is published" would be wrong and is not required), the receivers' jitter buffers
     see no gap, and **a UI that left the room track enabled, a press race, or a microphone switch
     (`setMicDevice` → `replaceTrack`) cannot let speech into the room**. The whisper state is set in the core
     **before** the press call returns, and cleared only after the end marker has been sent. If a test shows
     clicks at the receivers with the silence frame, the choice is the code's but the property (no speech payload
     leaves) is not negotiable. The UI also disables the room track and treats whispering as muted, but nothing
     depends on that;
  4. the node sends no other room signal that depends on speech (speaking ring, level, "talking" markers). The
     whisperer's own screen shows "whispering to X", not "speaking";
  5. the whisper audio takes its own path (§7.3), never `PublishAudio`.
- **When it ends** (any of: release; the 60 s limit; the whisperer mutes or deafens itself or **changes its
  microphone** (the whisper branch is torn down and a new press is needed); the target leaves, is
  removed or its seat is not in the newest manifest, checked **once per second**; the room switch goes off; the
  call ends) the public microphone returns **at once**, locally, with no message: `track.enabled` back to what the
  user had, `vad_state` follows the real level again.
- **If the press cannot start** (no `wv`, no session in 3 s, the whisperer is muted, a limit of §8) the public
  microphone is **not** muted and nothing is sent. The whisperer's screen shows "pressing" only after the offer has
  gone out; it learns nothing about the target (§11: no receipt, AD20), so it may speak up to 60 s to nobody if the
  target drops the whisper (blocked, over a limit, switch off). That is accepted and said in the screen's help.
- A visible fact is left: for up to 60 s the member's public stream is quiet (T-12). The UI must not claim the room
  "cannot tell".

### 7.2 The target: nothing leaves, and the marker

When the target accepts an offer (§8) it:

1. opens `ct`, derives `k_unit`, and records the whisper by `(session peer, wid)` in memory only;
2. gives its screen one event `callwhisper` with `group`, `room`, `callId`, `from` (the whisperer's call peer: a device ID on v2, as the tiles of the call are keyed),
   `phase` = `start`; the screen shows "whispers to you" on the whisperer's avatar and plays the whisper slightly
   "closer" (a local gain and a short filter; **nothing of it is on the wire**);
3. plays the units as they open, in order, through its normal jitter buffer;
4. gives `callwhisper` `phase` = `end` on the end marker, on **no unit for 2 s** (its own clock), at the 60 s limit,
   when the whisperer leaves the call or is removed, when the target's own call ends, and when the room switch goes
   off.

The marker comes **only from the target's own node**; the room's other members get no event.

**What must not carry it onward** (verified in `call.service.js`: `openMic` `echoCancellation: true`;
`shareViaWebview` `restrictOwnAudio` / `systemAudio: 'include'` and `guardScreenAudio`, which ends as
`'own-audio-excluded'`, `'echo-cancel'` or `'none'`; `getDisplayMedia` is called nowhere else):

- **Played through the page's normal output**, as a remote track of the local bridge in the same audio graph as
  the room's voices (§7.3; a native player or a second output is not allowed): that is what the platform's echo
  canceller uses as the reference, and what `restrictOwnAudio` leaves out of a captured system sound. Then the
  target's **room microphone** is protected by the same echo cancelling that protects the room's voices from it.
- **A shared screen with system sound: only `'own-audio-excluded'` is enough.** `'echo-cancel'` is a weakening
  (an echo canceller leaves a remainder, and the code itself notes "at some cost"); a remainder of a whisper would
  reach every viewer. So while the target shares a screen **with sound**, its node accepts whisper **only** when
  `guardScreenAudio` returned `'own-audio-excluded'`; on `'echo-cancel'` and `'none'` it **does not accept** offers
  (silent drop, §8 step 2) and **ends** a whisper that is playing when sharing starts. The target's screen says
  "whisper is unavailable while you share the sound of the screen"; the whisperer learns nothing (§11). A target
  that shares a screen **without** sound, or none, is not affected. The same refusal applies when the microphone
  is opened with echo cancelling off.
- **Not a stream, not recorded.** The whisper never enters `PublishAudio`, the dispatcher, a REWIND ring, a clip, a
  recorder or a log. It is not put in the audio slots (`audioSlots`) of the room's voices, so the room's speaking
  ring and levels of the target are not moved by it. A whisper played on open speakers can still be picked up by
  the target's room microphone **below** what the echo canceller removes: the screen advises headphones (T-17).
  The real behaviour of the platform echo canceller on the webview's audio graph is **not proved by this text**;
  it is a gate of acceptance of the implementation (R19, R20).

**When the state changes** (the whisper ends at once; the whisperer drops any pending offer):

| Change | Effect |
|---|---|
| the whisperer or the target leaves, is kicked, times out, or rejoins (a new `join_salt`/`gen`, a new `wk`) | the whisper ends; a new press makes a new `wid` and a new `K` |
| the coordinator changes (takeover) | none: the whisper is on a pair session, not on the tree |
| the key epoch changes because of a **third** member (join, leave, kick) | **none**: `K` does not depend on the room's keys. `ep` in the offer is a binding, not a lifetime |
| the key epoch changes because the target or the whisperer is removed | ends (the first row) |
| a member moves to another bridge slot or tree position | none: the path is the pair session |
| the target's seat is not in the newest manifest the whisperer knows | the whisperer checks once per second and ends the whisper |

### 7.3 The codec and the channel between the page and the core

Checked in the code: the core has **no Opus codec** (the core builds with `CGO_ENABLED=0`; `go.mod` carries no
Opus), and the page does not use WebCodecs anywhere. The page's room audio is a local `RTCPeerConnection` to the
core's media bridge (`internal/services/call/bridge`, pion): the page's own WebRTC stack encodes and decodes Opus,
and the core handles **RTP packets that carry Opus** (`onBridgeRTP`). The whisper uses **that same machinery**;
it needs no new codec, no WebCodecs and no `RTCDataChannel`:

- **A new bridge role `whisper`**, beside `mic`, `screenaudio` and the voice slots: **one sending transceiver**
  (the whisper branch: a clone of the microphone track with the same `echoCancellation`, `noiseSuppression`,
  `autoGainControl` as `openMic`, so the room from the whisperer's speakers does not enter the whisper) and **one
  receiving slot** for incoming whispers. Both are negotiated in the existing SDP exchange (the page already
  edits the SDP, `opusStereo`).
- **The Opus parameters are set in the SDP:** 20 ms frames (`minptime=20;maxptime=20`), **constant bitrate**
  (`cbr=1`), mono, a cap of about 24 kbit/s (`maxaveragebitrate=24000`), **no DTX** (`usedtx=0`) and no in-band FEC
  that lengthens a frame: so every packet is about 60 bytes and none is larger than the 120 bytes of §5. The core
  **drops** an RTP payload longer than 120 bytes and never lengthens `len`.
- **Core to core:** the core takes the RTP of the whisper role, strips the header, puts the Opus payload into one
  unit (§5) and sends it. The browser's audio engine drives the cadence, so a hidden or minimised window (whose
  timers are slowed) does not slow the 20 ms rhythm of a whisper (R36); it is **not** a page timer. When no whisper
  is active, RTP of the whisper role is dropped at once, and the transceiver stays idle.
- **Core to page:** for an accepted whisper the core builds an RTP packet per opened unit (payload = the `len`
  bytes of Opus, a timestamp that advances by 960 per unit from `seq`, a fresh SSRC per `wid`) and writes it to the
  receiving slot, which the page plays in **the same audio graph and context as the voices of the room** (§7.2),
  so the echo canceller and `restrictOwnAudio` see it as the app's own sound.
- **`K` lives only in the core.** The page sees only Opus audio of the whisper role and never a key, an offer or a
  unit; no secret passes into JS. Encryption, the limits and the decisions of §8 are the core's.
- **Platforms.** Because this is plain WebRTC with the same Opus, it works wherever the room's voice works (every
  webview of the desktop app); it does not depend on WebCodecs (Chromium only).
- **`wv`** (§4) is announced only after the bridge negotiated the whisper role and the core can send and receive
  `CALL_WHISPER` under §5.1 (R32).

## 8. Limits, and the receiver is the judge

Counted by the **target**, from its own injected clock (AD13); the timers of its own that are periodic carry the
jitter of ±20 %. A datagram that fails any step is **dropped without an answer** (AD20: no code, no delay
difference, no event, **resources held for the same time**), so the whisperer cannot learn which step failed. The
order is **cheapest first, crypto last**:

1. **Per session peer, before anything else:** at most **120 `CALL_WHISPER` datagrams per second** (the 50 per second
   of a whisper, offers and some slack), in a token bucket of the receiver's own; the excess is dropped without
   being read; a datagram that is not exactly **150 bytes**, or has an unknown `kind`, is dropped. (The path-kind
   check of §5.1 comes even before this.) The **offer bucket** is applied in step 3, not here.
2. **Cheap state, no crypto:** the node is in a call; the session peer's account is a member of the group,
   **announced in the call**, not blocked, with the right to speak in the room and **not muted by a moderator**;
   the call's switch `whisper` is on and the node has **heard the room's state** (§10); the node's own state allows
   a whisper (**no shared screen sound unless `'own-audio-excluded'`**, §7.2); this node announces `wv` (§4), so it
   is a node that takes whisper at all; **and, when the call is in `stage` ([stage.md](stage.md) §6.2), the whisperer is a speaker** (a
   whisper offer or unit from a listener is dropped here, silently, like any refused step).
3. **Known `wid`, then the offer bucket.** `wid` is read from the datagram **without any crypto**. An offer whose
   `(session peer, wid)` is already **active** is dropped here, before any DH and **without spending a token** (the
   repeats of §5). An offer whose `(session peer, wid)` is in the **seen** set is dropped the same way. Only an
   offer with an **unknown** `wid` takes a token from the **offer bucket of the session peer: capacity 3, refilled
   at 3 per 5 s (0.6 per second)**. So the three copies of a first offer fit, a press 5 s later finds its tokens
   again even if the first copy of every press is lost (a press then spends at most two), and the sustained rate
   of DH for unknown `wid`s stays at about 0.6 per second per peer (R35).
4. For an offer: `t` within **±30 s** of the corrected clock; `ep` is the epoch this node knows, the one before, or the next one (a sender may know a switch a moment earlier; implementation decision, MSG-VWHISPER-1 stage 2).
5. **Limits of the whisper:** at most **1 whisper start per 5 s per whisperer per room**, and at most **180 s of
   whisper time per whisperer per room in any 10 minutes** (counted on the target's clock from played time); at most
   **2 whispers playing** to this target.
6. **Crypto, the first one:** the seal opens (X25519, HKDF, AES-GCM). It costs one DH, and step 1's offer bucket
   bounds that to one per five seconds per peer.
7. Only now: the **seen** entry is made `(session peer, wid)` — **after** the seal opened, so an unauthenticated
   datagram can never take a place — and the whisper is recorded as active. Memory: per call at most **8 active**
   records and **256 seen** entries, each seen entry forgotten after **90 s** (the window of `t`, ±30 s, plus the
   limit of §8, covers a replay). When a part is full of live entries, a new offer is dropped and no counter grows.
8. For a unit of an active whisper: AEAD **first**; only after it opens, `seq` is checked against the window and the
   window moves. A unit that does not open, a `seq` already seen, a bad `len` or non-zero padding is dropped without
   moving anything. Per whisper: **at most 60 units per second** (nominal 50, the excess dropped, not queued), and
   **at most 60 s** from the accepted offer (by the target's clock, not the whisperer's).

A unit whose `wid` is not active is dropped with **no memory held**. A target that is not in a call, or is in a
call that the session peer is not a member of, drops everything at step 2.

Because the carrier is the pair session (§5), the only sender of garbage that reaches steps 6 to 8 is the session
peer itself; a third member or a relay cannot send a datagram on that session. The limits above stop a modified
whisperer from using the target's CPU; they do not stop it from being rude (a whisper every 5 s): the block (§6)
and the switch (§10) do that.

The whisperer's own rules: no whisper to oneself; the limits above applied to itself so as not to be dropped; stop
at 60 s even if the key is still held (the screen shows the limit).

## 9. Threats

Written to the pattern of `echofog-security-review`: scope, boundaries, assets, then one abuse case per boundary.

**Scope.** Two members' sealed pair key, the 150-byte datagram, the announcement members `wv` / `wk`, the target's
marker, the whisperer's silence of the room, the limits. **Boundaries crossed:** a member's node → the end-to-end
session to the target (direct or relay/2 circuit); the call's rights and switches; the screen bus; the audio graph
of the UI (mic, speakers, screen capture). **Assets:** what is said in a whisper; who whispers to whom and when; the
target's trust in the marker.

| # | Adversary | Abuse case | Why it fails (or the residue) | Test |
|---|---|---|---|---|
| T-1 | A **member that carries the room's packets** (relay on the tree, bridge) | collects datagrams, tries every key it holds (epoch key, `k_sender`, media key) | it is **not on the path** (§5): the whisper is on the pair session, and the room's tree never carries it. If a datagram is misrouted to it anyway, the unit is under `k_unit` from `K`, which only the whisperer and the target hold (§3), and the offer under a `wk` it does not hold. **Residue:** none for content | R1 |
| T-2 | **Replay** of a captured offer or units | resend an offer later or to the same target; resend units | the session's AEAD; `(session peer, wid)` in the seen set for 90 s; `t` ±30 s; `seq` window after AEAD; after the end or 60 s no state accepts a unit | R4, R5 |
| T-3 | **Forged offer** in the whisperer's name | a member sends an offer as the victim | it is not the victim's session: the datagram arrives from the forger's own session and is judged against **its** rights and limits, and "from" is the session peer, not a field. There is no `From` to forge | R6 |
| T-4 | **Redirect** | replay A's genuine offer to member C | the offer is in A's session with the target; C cannot get A's session datagram, and an offer re-sealed for C would need A. Both device IDs and `target_wk` are in the HKDF info, so a copy opened elsewhere fails | R7 |
| T-5 | A **moderator, starter or coordinator** tries to listen | asks for `K`; reads the path; switches the room off mid-whisper | there is no message that carries `K` to anyone but the target; the coordinator is not on the path; `rcfg whisper:false` only **ends** whispers. Rights are read at every use | R3, R9 |
| T-6 | **Resource exhaustion** by a modified whisperer | offers ×1000/s, units ×10 | per-peer buckets **before** any crypto (§8 steps 1–3); seen entries only after the seal opens; bounded counters (8 active, 256 seen, 90 s); the excess is dropped, memory flat | R10, R17 |
| T-7 | **Seen-set jamming** ("whisper jammer") | a member floods offers with random `wid` to fill the 256 places and block honest whispers for five minutes | **closed**: entries need an opened seal, are keyed `(session peer, wid)`, and live 90 s; the offer bucket gives a peer at most one new entry per 5 s. A peer can fill only its own keys | R17 |
| T-8 | **Pair key or nonce reuse** | a client reuses `K` | `k_unit` includes `wid`; the receiver refuses a repeated `wid`; `K` comes from `crypto/rand` per press; the test checks two presses give two keys | R8 |
| T-9 | **Metadata** | an observer of the session's carrier, of the network, of the room | **Content:** none. **Network:** the session between the two devices is visible as any session is (the pair and its time, as for any e2e session); inside, **every datagram is 150 bytes, every 20 ms**, offers and silence alike, so loudness and pauses are hidden; only the **start, end and length** (a stream of 50 per second for up to 60 s) show. chat/2 is **not** used for control, so its relays and mailboxes learn nothing. **Room:** the whisperer's public stream goes quiet (T-12); `vad_state` is held at "not speaking" (§7.1), so the room sees a person who stopped, not a person who talks to someone. **Correlation:** an observer who sees both the whisperer's room traffic and its traffic to the target (the whisperer's ISP, or a relay that carries both) sees the room stream go quiet at the very moment a 50-per-second stream to the target starts, and so can name the target without reading anything; this is not removed here (§9 residual risk). **A new session** between two members that are not tree neighbours is a new connection visible to the network and, on a direct path, shows each its address: allowed only where §5.1 says (not in `relay`, proxy or anonymous mode) | R12, R18, R30, R31 |
| T-10 | **Marker abuse** | make the target show "whispers" for a non-whisper, or hide it | the marker comes only from the target's own node after an accepted offer; nothing on the wire is a `callwhisper`; a datagram with no accepted offer plays nothing | R13 |
| T-11 | **Harassment** by whisper | repeated whispers to one member | §8 step 5 limits; the target's block (§6); the room switch (§10). **Evidence:** a whisper is kept nowhere and cannot be shown to a moderator, so a complaint has no recording; recorded as a residual risk for MSG-MOD (no audio capture is proposed) | R10 |
| T-12 | Modified **whisperer keeps the room stream open** or sends the same to the room | the silence of the microphone is the sender's behaviour | harms only the whisperer; the receiver cannot enforce what a sender transmits. The UI says "the room mic is paused", never "the room cannot hear you" | — |
| T-13 | **Downgrade** | an old node; an attacker removes `wv` | no fallback: no `wv`/`wk` → no whisper; there is no weaker mode and **no whisper over the room path** | R14 |
| T-14 | **Wrong call or room** | an offer read against another call | `call_id` is in the HKDF info; a node in another call, or none, drops at step 2 | R15 |
| T-15 | **Later key theft** | steals an identity key or the node after the call | no static DH; `eph` destroyed after sealing; `wk` private, `K` and `k_unit` wiped when the whisper ends, on timeout and when the call is left (R16, extended). **Residue:** the target's device that plays a whisper can record it; out of scope | R16 |
| T-16 | **Logs and screen** | `K`, `wid`, node IDs, text in logs or in a history | `K`, `k_unit`, `eph`, `wk` private are wiped after use; the logs name the datagram kind and a short call tag only (call-events.md §7); the screen event holds no key | R16 |
| T-17 | The **target's speakers** | the whisper is played aloud and the target's room microphone picks it up; or a screen share with system sound carries it | played through the page's output the echo canceller and `restrictOwnAudio` apply as for any voice (§7.2); while a screen is shared with sound, a whisper is accepted only at `guardScreenAudio` = `'own-audio-excluded'` (`'echo-cancel'` leaves a remainder, so it is refused as `'none'` is). **Residue:** on open speakers a whisper can still bleed into the room microphone below what cancelling removes; the screen advises headphones (a measured manual test, R19) | R19, R20 |
| T-18 | **VAD and indicator leaks** | `vad_state`, the speaking ring, the level carry the whisper's time and length to the room | §7.1: the UI treats whispering as muted, the core forces the flooded signal to "not speaking" | R18 |
| T-19 | **Late entry** | after a moderator switched whisper off, a restarted target accepts whispers until it hears the setting (call-events.md §5.1, up to about 45 s) | §10: a node accepts whisper only after it has heard the room's state or has been in the call for 50 s | R21 |
| T-20 | **Hidden channel in the padding** | a modified sender hides bits in `len` or the zero padding | `len` > 120 (except the end marker) or non-zero padding drops the unit (§5); the decoder gets exactly `len` bytes | R22 |
| T-21 | **Route and anonymity bypass** | a whisper opens a direct session to a member that the call route or the anonymous mode would never reach, or goes on a path kind the route forbids | §5.1: send through `route.Send`, receive through the path-kind check of `Deliver`; no new session in `relay`, proxy or anonymous mode; no fallback to another path kind; fail closed (no whisper, room mic untouched) | R30, R31 |
| T-22 | **UI fault lets speech into the room** | the room track left enabled, a press race, `setMicDevice` → `replaceTrack`, a toggle during the whisper | §7.1 item 3: the core rewrites every mic RTP payload to the silence frame while a whisper is active; the property does not depend on the UI | R33, R34 |
| T-23 | **Reflection, cross-session and cross-call use** | a unit sent back to the whisperer; a unit with the `wid` of another session; an offer sealed to the previous call's `wk` | both device IDs are in `info` in a fixed order (whisperer, target), so a reflected copy derives another key and fails; `(session peer, wid)` keys the state; `wk` is per call | R38, R39, R40 |

**Residual risk.** (1) The start, end and length of a whisper, and the pair of the session, are visible to whoever
sees the session's carrier, as for any session; the room sees a member go quiet for up to 60 s, and an observer of
both the room traffic and the traffic to the target can **correlate** the two (the room stream quiets when the
50-per-second stream starts) and name the target. (2) T-12. (3) The
target is the judge of its own limits, so a modified target can accept more; that harms only itself. (4) A whisper
is not unrecordable by the target, nor by a microphone near its speakers (T-17). (5) Complaints have no evidence
(T-11): MSG-MOD's decision.

## 10. The room switch and the registry

- The switch is **`whisper`**, a room switch of call-events.md §5: **on** unless a moderator sets
  `{"whisper": false}` with `rcfg`. A receiver applies it **now**: a whisper that is playing when the switch goes
  off **ends at once**, and offers after it are dropped (§8 step 2).
- **Late entry.** A node that has just entered the call, or restarted, does not yet know a switch set before
  (call-events.md §5.1). For confidentiality that gap is harmless, for harassment it is not: such a node accepts
  whisper **only after** it has heard the room's state (an `rcfg`, or an `alive` of a moderator that carries `s`, or
  an `alive` of a moderator without `s`) **or has been in the call for 50 s** (one full `alive` interval of 45 s and
  the jitter), whichever is first.
- The names `door` and `knock` stay reserved; `whisper` is not reserved and is not the door.
- Whisper may also be turned off for **every** room by a group policy; that belongs to MSG-MOD and is not defined
  here.

## 11. Not in this version

A whisper to several targets in one press; a delivery receipt or "heard" mark (a refusal oracle, AD20); a reply
that opens a whisper by itself; text whisper; whisper in a stream's chat; recalling a whisper; any tool that lets a
moderator **read** a whisper (none will exist); a durable whisper between calls; a whisper over the room's tree or
a bridge (an earlier draft allowed it; it is dropped, §12 Q1).

## 12. Open points for the TEO

| Q | Point | Proposal |
|---|---|---|
| Q1 | The datagram type of §5 needs a number | `CALL_WHISPER` = `0x14` in `registries.md` §2 (row: `kind ‖ body`, 150 bytes, services.md §9.4 → this document) |
| Q2 | The 0.3.x product runs the v1 call layer on the v2 runtime (`v2CallBackend`); a pair session between two members may not exist | the whisperer opens it (§5, 3 s); no whisper without it; v1-only builds do not announce `wv` |
| Q3 | `wv`, `wk` as members of the announcement, and the `whisper` switch | **done in this revision** in call-events.md §1, §5 and §6 (marked as part of MSG-VWHISPER-1), so the two documents do not diverge before the code; the rows of §4 remain the definition |
| Q4 | "Slightly closer" is a local effect | confirmed local: no wire field |
| Q5 | Encoding on the desktop: the core has no Opus (`CGO_ENABLED=0`) | **decided in §7.3**: the page's own WebRTC Opus through a new bridge role `whisper` (RTP in and out of the core), `K` only in the core; no WebCodecs, no data channel |
| Q6 | Silence frame of §7.1 item 3 (`F8 FF FE`) in place of dropping the mic RTP | confirm with the receivers' jitter buffer; if clicks, a different valid silent frame, the no-speech property fixed |

## 13. The tests this document needs

R1–R40, in `reports/MSG-VWHISPER-1-spec.md`: one per row of §9, red first, plus the vectors of §3 and §5
(`vectors/vwhisper.json`: seal, `k_unit`, an offer, a unit, the end marker; to be checked against a second
implementation as for noise3).

## 14. Notes of the implementation (MSG-VWHISPER-1, stage 2)

Where the code made a choice the text left open, or went one step beyond it:

- **`ep` tolerance.** A receiver accepts `ep` equal to its own epoch, one before, or one after (§8 step 4): a sender may know
  the next epoch one switch before this node. The binding is unchanged otherwise.
- **`from` of `callwhisper`** is the whisperer's call peer (the device ID on v2), the key of the tiles of the call (§7.2).
- **Numbering of an incoming whisper** on the whisper track: the core counts the played units of one whisper and gives each
  Opus frame an RTP sequence number and a timestamp of 960 per unit through the slot's `rewrite`; a lost datagram is a gap
  of the decoder's concealment, not a shift of time.
- **The gate** (`Service.syncGate`) is set from the state under its own lock, so a press that starts while the earlier whisper
  is still finishing is never undone by the finish.
- **A node announces `wk` only inside a call it has entered** (the key is made on entry and destroyed on leaving); the first
  announcement a member makes after joining is its next `alive`.
- **Deafened nodes** do not accept whisper (silent drop), and neither does a node that shares a screen with sound unless the
  sound leaves the app's own audio out (`own-audio-excluded`); a native capture of system sound is treated as "none".
- **Vector.** `vectors/vwhisper.json` (add-only) fixes the offer, the first unit and the end marker for given keys, nonce and
  clock; `internal/v2/call/whisper/testdata` holds the copy checked by `TestVectorMatchesTheFile`.
- **Admission is kept for the whole whisper** (return 1): about every 200 ms the node asks again whether each whisperer that is
  playing is still admitted (§8 step 2: blocked, muted by a moderator, the room's switch off, the node deafened or sharing
  sound without a guard) and ends the whisper of one that is not; a whisper of this node ends when the room's switch goes
  off or this member may no longer speak in the room.
- **`Press` checks** the room's switch and the member's own right to speak before it touches the gate (`ErrWhisperOff`).
- **`wv` waits for the page**: it is announced only after the page tells the core that it negotiated the whisper line
  (`SetWhisperLine`), as §7.3 says; an old cached page never does.

