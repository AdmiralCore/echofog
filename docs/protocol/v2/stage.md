# Stage: speakers and listeners in a voice room (stage)

Status: **draft 3 plus conditions U1 to U3 and notes M4, M5, M6, M8 of the third review** (MSG-STAGE-1, part 1; draft 2 answered `reports/MSG-STAGE-1-spec-accept.md` S-1 to S-9,
draft 3 answers N-1 to N-5 and the TEO's decision of order 748; the conditions are in §2, §3.5, §4.3, §6.3 and §10 and are marked **(U1)**, **(U2)**, **(U3)**, **(M4)** and so on).

**Precondition: CALL-SIGN-1** (`7aacd3bc`). The judge of §6.2 rests on who signed a unit. Today a receiver takes the list of signers
(`p.Signers`) from the media key that the **coordinator** sends and checks it against nothing of its own; a modified coordinator can name its own key for a
speaker. CALL-SIGN-1 closes that: the receiver builds its **own map** (account/peer → signing key `sk`) from the members' own `call`/`alive`
announcements, and accepts the coordinator's `p.Signers` **only where it matches that map**; a mismatch means the unit is **dropped**. This document assumes it
(§6.3): **there is no STAGE code before CALL-SIGN-1 is merged**, and the coordinator's honesty is **not** a premise of the stage. Part 2 (watching together) and part 3 (4K60 for viewers) are separate documents and are not in this one.
This document is **application layer**: it adds no frame, no proto field and no wire number; it rides in the call
announcement of [call-events.md](call-events.md) and in the media dispatcher of the call service.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted as described
in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. What a stage is, and is not

A **stage** is a mode of one running voice-room call. In the mode **`stage`** only the **speakers** are heard; every
other member of the call is a **listener**. A listener may **raise a hand**; a **host** may **give** a listener the
word (the listener becomes a speaker) and **take** it back. The mode and the speakers are the call's, not the
room's: they last as long as the call and are forgotten with it.

It is not a permission system of the group. The rights of the group (who may call, who may speak in the room,
who is blocked or muted) are unchanged and are checked first (call-events.md §3.1 item 3); a stage can only **take
away** the word from a member who has it by those rights, and can never give it to one who does not.

The one property this document exists for: **in `stage` a listener cannot be heard, not even by a modified client,
and not by any road it can find**: not by voice, not by the sound or the picture of a screen or a camera, not by a
whisper (§6.2). The sender's screen and the sender's core stop its own roads (§6.1), but those are courtesies;
the **receiver** is the judge (§6.2). The property is **fail closed** (§6.3): nothing a member can withhold, omit or
fake (a signing key, a key exchange key, a message) makes it audible. It is a property of **integrity**, not of **availability**: the coordinator or a member can still **mute** anybody (name a wrong key for a speaker, refuse a key), and this document does not promise otherwise (U3). "Any road" means the roads of **sound and picture** (voice, the sound of a screen, the picture of a camera or a screen, a whisper); the events of §6.2 item 3 are not cut; the only ways out of `stage` are the ones
a host takes (§10) and the end of the call.

## 2. Terms

| Term | Meaning |
|---|---|
| mode | `open` (the call as it is today: everyone with the right to speak is heard) or `stage` (§1) |
| starter | the account that started the call |
| host | the **starter** (U1: only a starter **confirmed by an authenticated sender**, see below), or a **moderator** of the room (call-events.md §3: a member for whom the room's rights say *moderate*, read by the receiver from **its own copy of the group log**, at every use). The coordinator of the call is **not** a host because it is the coordinator (§5) |
| speaker | a **peer** named in the roster, **or the one peer of a host's account whose signing key the receiver holds in its own map and that does not conflict** (U2: CALL-SIGN-1 §2.2 item 6 keeps one key per account; a **second device** of a host, or a device whose key shows `Wrong`, is **not** a speaker until it is in the roster, and it does not flash in and out while the verdict changes) |
| listener | every other member of the call |
| roster | the call's stage state: `n` (epoch), mode and the list of speakers, issued only by a host (§4) |
| hand | a listener's request for the word: one bit per member, held by the hosts' nodes (§3.2) |
| confirmed starter (U1) | the right of the **starter** is given only when the starter is **authenticated**: the account that sent the `call` (chat/2 proves the sender), or the id the door fixed (`doorAnnouncementOK`). A starter learned from the `f` member of an `alive` (a claimed field, taken from the first announcement a node hears) is **not** confirmed: it is not a host and it has no precedence. While the starter is unconfirmed the hosts are the moderators only, and a moderator's `stage` is judged by the moderator rules of §4.1 (`n` ≤ `held` + 16, and ≤ 64 from nothing). A node confirms the starter when it hears the `call` of it, or an announcement the door vouches for |
| call peer | the device that is in the call (a `PeerID` of the call service); an **account** is a node ID of the group |
| peer ↔ account | taken **only from an authenticated channel**: the call's `call`/`alive` announcement is a chat/2 message, authenticated as the account that sent it; the call peer (device) that the announcement names for itself is bound to that account **only if** it is the device the chat/2 session proves. A claimed field in a payload, a name or a `from` is never a binding (§6.2) |

## 3. Events

All four are **ephemeral events** of the registry of call-events.md §3, judged by steps 1 to 8 of §3.1 (with the
exception of §10 for the closing `stage`), never in the log (§9). The rows to add to the registry are in §10.

### 3.1 `hand` (a listener raises or lowers a hand)

`{"v":1,"k":"hand","g":..,"r":..,"c":..,"e":{"u":1}}`: `e.u` is `1` (raise) or `0` (lower). Who: `member` who is in the
call. Rate: 1 per 5 s per sender per room. Size 512.

**It goes only to the hosts.** A listener's node sends `hand` to the **hosts it knows** (the starter, if in the call, and the
moderators of the room by its own copy of the log; at most 8 messages), never to the other members: a modified listener
cannot read other members' hands from the wire, because they never come to it (S-8). A receiver that is **not a host** drops a
`hand` (the judge: it was not meant for it). A host's node sets or clears one bit for the sender in the **hand set** (§3.2); a `hand`
while the mode is `open` is accepted and kept (a member who raises a hand while the host is switching on the stage is not lost).
Screen event `callhand` (`group`, `room`, `callId`, `from`, `up`) to a host's node only.

### 3.2 The hand set (bounded memory)

A host's node keeps for each call at most **32** raised hands, and for each hand only the sender's peer and the time **it**
saw the hand (the order of the queue is the order of arrival at that host's node; the message has no time). A 33rd raise is dropped.
A hand is cleared by: `hand` with `u`=0, the sender leaving the call or being removed, the sender being **given the word**,
a revoke (§3.4), the end of the call, and **180 s** after it was raised without an answer. A non-host node keeps just the
bit of its **own** hand to show the user.

### 3.3 `give` (a host asks the issuer to give the word)

`{"v":1,"k":"give","g":..,"r":..,"c":..,"e":{"p":"<peer>","n":<epoch>}}`. Who: `host`. `e.p` is the call peer named (base64url,
43 characters), `e.n` the epoch the sender holds (§4). Rate: 10 per 10 s per sender. Size 512. `give` is a **request** from a
moderator to the issuer of rosters (§4.1); it changes nothing by itself. A receiver that is not the issuer ignores it (no state, no event).
The issuer, when the sender is a host now and `e.p` is a member announced in the call (with a signing key, §6.3), builds the next roster with
`e.p` added (at most 16 speakers) and sends it as a `stage` (§3.5). The starter, being the issuer, does not send `give`: it sends `stage`.
**The issuer coalesces:** requests and changes that arrive within 500 ms are one `stage`, so that six grants at once are one roster and
do not meet the rate of `stage` (S-9e).

### 3.4 `take` (a host takes the word back)

Same shape as `give` with `k` = `take`. The named speaker leaves the roster. A moderator cannot `take` from the **starter** (a roster
that removes the starter's own peers is not applied); the starter's word is taken only by the starter (`take` naming itself) or by leaving.
`take` of a peer that is not a speaker is ignored. A `take` is followed by the redundancy of §4.4.

### 3.5 `stage` (the roster)

`{"v":1,"k":"stage","g":..,"r":..,"c":..,"e":{"n":<epoch>,"m":0|1,"sp":["<peer>",...]}}`. Who: `host`. `e.n` a number (1 .. 2^31-1),
`e.m` the mode (`0` open, `1` stage), `e.sp` at most **16** peers, base64url, 43 characters each (so the message stays under
1024 bytes: 16 × 46 = 736 plus the frame). Rate: 5 per 10 s per sender per room. Size 1024. This is the **only** message that
changes what a receiver judges (§6.2); `give`, `take` and `hand` change nothing by themselves.

The receiver applies a `stage` only if **all** hold:

1. the sender is a host **now** by the receiver's own copy of the group log, and is in the call (it announced itself);
2. **the epoch is in range** (§4.1, the guard against a frozen epoch): see §4.1 for the rule by issuer;
3. `sp` has no duplicates, every peer is a well-formed one (43 characters, 32 bytes), and it names no peer of an account that is a host (hosts are speakers by §2) and does not name the starter's peers out. **(M4)** A peer need **not** have been announced to the receiver: a node that entered late has not heard the `alive` of the speakers, and a rule that wants it would make it drop the whole roster and wait up to 55 s. Whether a named peer can be heard is decided by the receiver's **map of signing keys** (§6.3): no key, no voice. The issuer itself names only peers that are announced in the call with a signing key (§3.3);
4. a mode switch to `m` = 1 needs the room's switch `stage` on (a member that cannot obey it is left out, §6.3, and does not block it); a mode switch to `m` = 0 is
   always allowed to a host (§10).

Otherwise it is dropped whole. When it applies, the receiver replaces its roster by it, clears the hands of the peers of `sp`, and gives its
screen `callstage` (§8).

**One roster for any order (S-6).** Two rosters with the same `n` are ordered by the **precedence of the issuer**: the starter before every moderator; between
moderators the one with the **smaller account ID** first. A receiver that holds a roster of epoch `n` **replaces** it by another of the same `n` from an issuer of higher
precedence, and drops one of lower precedence; so every node ends on the same roster whatever the order of arrival. The roster hash `sr` of §4.3 shows a node that
still differs.

## 4. The roster and its epoch

The roster is `{n, m, sp[]}`. A receiver that never saw one is in **`open`** with `n` = 0 (§4.3 explains why that is safe). `n` only grows. The roster of a call is dropped with the call.

### 4.1 The issuer, and the guard against a frozen epoch (S-3)

To make one issuer of rosters at a time, a **host's node** that wants a change sends the `stage` itself if it is the **starter**; a **moderator's** node sends
`give`/`take` to the starter if the starter is in the call, and sends the `stage` itself only when the starter is not in the call (it **left**, or its `alive`
is older than 150 s). The starter's node, on a `give`/`take` from a moderator, applies the checks of §3.3 and sends the `stage` with `n` + 1. The **coordinator is
not the issuer**. This is the rule for an honest node; **a receiver does not check it**, so the receiver's own rule must keep a dishonest moderator from freezing
the epoch:

- A `stage` from a **moderator** is applied only if `held` < `n` ≤ `held` + 16. A node that holds nothing (`held` = 0, a late entry) applies a moderator's `stage`
  only if `n` ≤ 64; otherwise it waits for the starter's (§4.3 sends it) or for a smaller step.
- A `stage` from the **starter** is applied if `n` > `held` (any step up to 2^31-1): the starter can always step over whatever a moderator reached. The starter's
  first roster after it comes back has `n` = (the largest it has heard) + 1.
- A roster of a moderator can never lower or change a roster of the **starter** of the **same** `n`; and a moderator cannot take the word from the starter (§3.4).

So a moderator who sends `n` = 2^31-1 is not applied at all, and one who climbs by 16 at a time is overtaken by the starter's next roster. When no starter is in the
call, moderators move the epoch by at most 16 per roster, and at 5 rosters per 10 s that is bounded and recoverable when the starter returns.

### 4.2 The starter leaves: transfer of the host

The **starter** is a host for as long as it is in the call. When it is not in the call, the hosts are the **moderators** that are, and the first of them that sees the
starter gone (no `alive` for 150 s, or `leave`) is the issuer (the smallest account ID if two see it at once; the precedence of §3.5 settles the rest). When the starter
**comes back** it is the issuer again. If **no host is in the call**, the roster stands as it was: speakers keep the word and nobody can give or take it until a host
enters (§11, open question 3); the receivers **never** fall back to `open` by themselves, so that a host leaving cannot open the microphones of a room the host closed.

### 4.3 Late entry, restart, and the roster hash

A node that enters the call, or restarts in it, has `n` = 0. **The signature does not help here:** it tells a member of the call from a stranger, **not a listener from a speaker**,
so the signed voice of a listener passes the signature check of any node, and a node that has not yet heard the roster would play it. (Draft 2 said the gap existed only for a node
without a signers list; that was wrong.) The rule is therefore a short **hold**, then **fail closed where the node knows**:

- **A node that has not received any announcement of a host** (a `stage`, or a `call`/`alive` of a host with `sm`) **while a host is in the call** (a member that the node's own copy of the log
  names a host, announced in the call) **drops, without any buffer (M4), the voice of every non-host peer until the first `stage` or `sm` arrives, at most 3 s**; after 3 s it plays by what it holds
  (the next item). "Hold" means **drop**, not queue: nothing is kept for later and no memory grows with it (a queue would need a bound and could play a listener's old words). The cost is the first words of a speaker in the first 3 s of a late entry, once per entry; what is said after it is not lost (R46).
- **A node that knows the call is in `stage`** (an `sm` = 1 from a host, accepted **only from a sender that is a host** by the receiver's own copy of the log, S-9a) **drops the voice of
  everyone but the hosts' peers until it holds a roster**, with **no time limit**; if no roster comes the node stays closed and the screen says "waiting for the stage".
- **The honest boundary.** If every announcement of the host is lost (the on-sight `stage`, the `alive` with `sm`), the node plays as `open` after the 3 s hold, until the host's next
  `alive` carries `sm` (at most one `alive` period, 45 s) or the repair of item 2 below reaches it. In that window a listener who speaks **at the moment** a node enters can be heard
  by that node, and only by that node. The red test for it (R19) is exactly this: a listener speaks at the moment of entry, and the late node must not play it within the first 3 s, and
  must not play it after the first `stage`.

Two announcements bring the roster, both **from a host**:

1. **On sight.** When a host's node sees an account announce itself in the call for the first time and the call is in `stage`, it sends that account the current `stage`.
2. **In every `alive`.** Every member's `alive` carries **`sn`** (the epoch it holds) and **`sr`** (the first 8 bytes of SHA-256 of the canonical roster bytes
   `n ‖ m ‖ sorted sp`, base64url, 11 characters). A host that sees a member's `sn` below its own, **or the same `sn` with a different `sr`** (the split of §3.5), sends
   that member the current `stage` (at most **1 per 10 s per member**).

### 4.4 Taking the word back: the delay, stated (S-7)

`take` and a `stage` that removes a speaker reach a receiver like any chat/2 message, so the word is taken **when the receiver applies the roster**, not
before. The bound is: normally one network delay; if the message is lost or held by a mailbox, **at most one `alive` period plus the repair of §4.3** (45 s + 10 s = about
**55 s**), and a unit has no epoch, so an ex-speaker is heard by a receiver that has not yet applied it until then. The sender therefore sends a roster that **removes** a speaker **three times**
to every member (at 0, 500 ms and 2 s; the receiver applies the first and drops the repeats as `n` not above, **without counting them in the rate of `stage` (M5)**, so that three changes in 10 s are all applied), and the core of the ex-speaker stops its own microphone at once
(§6.1). This is a **bounded and stated** delay, not an instant revocation; a host that needs the instant one ends the call or removes the member (services.md §9).

## 5. Who decides what

| Decision | Who | How the receiver checks |
|---|---|---|
| switch the mode on | a host | the `stage` has `m` = 1, the sender is a host now, the room switch is on |
| switch the mode off | a host, or a moderator by the room switch (§10) | the sender is a host now; or the room switch is off |
| name a speaker | the issuer (§4.1) | the `stage` names it and passes §3.5 |
| take the word | the issuer, or the speaker itself | the speaker's own `take` is applied by its node first |
| raise a hand | a member | a bit at the hosts' nodes only |
| be the coordinator | the election of the call | not a stage right: the coordinator builds the tree and the media key and **has no say** in the roster |
| remove a member from the call | a host (services.md §9) | unchanged by this document |

The rights are read **at every use**, from the receiver's own copy of the group log. A moderator who loses `Manage` loses the stage at the next message of theirs;
a roster they issued before **stays** until a host replaces it.

## 6. The places where the word is enforced

### 6.1 The sender's core (one road of each kind)

`PublishAudio` is the one road of the local microphone into the room (vwhisper.md §7.1). In `stage` and when the local node is **not** a speaker: the core
**drops the payload** (it does not send silence frames; a listener is not heard and is not seen speaking), `SetVADState` and `OnActiveSpeaker` report "not speaking"
for the local node whatever the page does, `StartStream` (screen, camera, and the sound of a screen) is refused, and a whisper is refused (`Press` returns
an error before it touches the microphone gate). A page cannot reopen a road: the gate is a state of the call manager, set by the node when it applies a roster,
like `SetWhispering`. These gates are for the **honest** client and its screen; they are not what the property rests on (§6.2).

### 6.2 The receiver (the judge), for every road

In `stage`, the receiver drops, **silently** (no answer, no event, no time difference: AD20, vwhisper.md §8), what a non-speaker sends by **any** road:

1. **Every media unit** whose broadcaster is not a speaker: the voice, the sound of a screen or of a camera, and every video unit of a stream (the judge reads the
   unit's broadcaster and its stream, not its kind: all of them). A node that is not the speaker's stream owner never subscribes a listener's stream to its
   tree, and the **start of a stream** by a listener (the stream announcement of the call service) is dropped by the coordinator and by every member. A stream that a
   member has when it becomes a listener is ended by every receiver at the roster that removes it.
2. **A whisper.** The target of a whisper applies the stage before step 2 of vwhisper.md §8: a whisper offer or unit from a **non-speaker** in `stage` is dropped, with the
   same silence as any refused step (vwhisper.md §8 gets a line for it; add-only). A speaker may whisper.
3. The **events** of call-events.md (a throw, a scrawl, a danmaku, dice, a clip) are **not** voice and are **not** cut by the stage; a room that wants them off in a
   stage uses their own room switches.

**The order of the checks in the dispatcher (an implementation requirement).** The broadcaster is read from the clear header and checked against the roster
**before the unit is reassembled and before it is decrypted** (before `reasm.add` in `authenticateUnit`: nothing of a non-speaker's unit is buffered, so a flood of them costs
a comparison and no memory), and then, for a unit of a speaker, the signature is checked against the key the coordinator named for that broadcaster (§6.3); an unsigned unit,
or one whose broadcaster has no signer entry, is dropped in `stage`. A relay SHOULD drop a unit whose broadcaster is not a speaker **before** it forwards it, to save the
tree's bandwidth; the relay is **not** the judge, and a relay that does not (an older node) changes nothing for the receivers, who drop it themselves. A relay MUST NOT decrypt
anything for this. A modified listener that claims a speaker's ID fails the signature; one that uses its own ID is not in the roster. The speaking indicator counts nothing for it.

**A speaker without the right.** The roster does not give the word to a member who has lost it by the group's rights: a receiver also drops a unit of a speaker who is **muted by a
moderator or blocked** by that receiver's own copy of the rights (call-events.md §3.1 item 3), exactly as in `open`.

### 6.3 What the receiver needs: signed units, and fail closed (S-1)

The judge of §6.2 works only if a receiver can tell **who sealed** a unit. The shared media key cannot (any member can seal under it, mediakey.go header). The call service has the
answer: in the **signed mode** the coordinator names the signers with the media key, and every unit under it ends with its sender's signature, checked against the
broadcaster's key (`media.VerifyUnitPayload`). **In `stage` the call is signed, and it stays signed whatever a member does:**

- **A host's node sends `stage` with `m` = 1 whenever it wants, and no member's missing `sv`, `sk` or `kx` blocks it** (N-3: one old or modified member cannot hold the start
  hostage, and a member who enters after the start is treated the same way as one who was already in). A member **without** `sv`, a signing key or a key exchange key is **left out of the
  stage**: it gets **no new key**, no voice (its units are unsigned and are dropped, §6.2; it is not named in the roster), and **it cannot end the stage or keep it from starting**.
  The host's screen names them: **"without the stage: X, Y"** (their names), with a **"remove" button** (the removal of a member of services.md §9). There is no timeout: they stay as they are
  until they get what they need (an update) or a host removes them. A speaker MUST have a signing key (§3.5 item 3).
- **The coordinator in `stage` MUST NOT fall back to an unsigned key.** Where `signersLocked` today returns nothing because **one** member has no signing key, and `rekeyTickLocked` then hands
  out a key without signatures to everybody, a coordinator of a call in `stage` instead names the signers **it has**, and keeps the call signed. The call stays signed whatever a member does.
- **Attribution does not depend on the coordinator (N-1, CALL-SIGN-1).** The receiver checks a unit against the signer key **of its own map** (account/peer → `sk`, built from the members' own
  announcements); it uses the coordinator's `p.Signers` only for a broadcaster whose entry **matches** its own map, and **drops** a unit whose entry does not match. A coordinator that names its own key for a speaker
  therefore gets nothing accepted (R44).
- **The receiver in `stage` drops every unit that is not signed by its broadcaster's key by the map above** (§6.2). **The test is by the key that opened the unit, not by whether a signer list exists
  (N-4):** the receiver tries the current, the previous and the room key (`openKeysLocked`); a unit that opened under the **room key**, or under any key for which `used.signers` is empty,
  carries **no signature** and is dropped in `stage`, **even when a signers list exists for the newer key**. The room key is known to every invited member, so a listener can seal under it with `Broadcaster` = a speaker; that unit
  must be dropped (R43).
- **The coordinator in `stage` (U3a).** In `stage` the coordinator MUST be a node that announced `sv` **and** `sk`. When the coordinator is an older node (no `sv`/`sk`), the call elects another coordinator among the members that have both (at the next change of the election), and until then the host's screen says why the stage is mute ("the coordinator cannot sign"). An old coordinator never makes the room silent without a reason on the screen (R49).
- **Availability is not promised (U3b).** A coordinator can name a wrong key for a speaker or refuse a key; a member can send a signing key that does not fit. Each of them **mutes** someone. What the stage guarantees is the **integrity** of who is heard (nobody who is not a speaker), not that every speaker is heard.
- **The switch (U3c).** Between the `stage` with `m` = 1 (or an `sm` = 1) and the first media key **with a list of signers**, nodes in `signedOnly` play nothing that is not signed. The coordinator therefore **reissues a signed key at once** on `m` = 1 / `sm` = 1 (no wait for the next rekey tick), and the window between the two is **measured** in a test (R50), not left to the tick.
- **The life of `signedOnly` (M6).** `signedOnly` belongs to the **call**, not to the manager: it is set when the node applies `m` = 1 (or knows `sm` = 1) and is **cleared** when the node leaves the call, when the call ends, when the stage is closed (`m` = 0, or the switch `stage` off) and when the call is replaced by another (R51: leave a stage call, enter an ordinary one with an older node, hear it).
- A member that is left out (above) cannot hear the speakers either: it has no new key. That is the price of fail closed, and the host sees it on the screen (§11, open question 8: refuse the entry instead?).

The **media key is not withheld from listeners** in this version: a listener must **decrypt** the speakers, and the call's media key is one symmetric key for sealing and for opening, so a
listener who can hear can also seal; what stops it being heard is the signature and the judge, not secrecy of a key. Withholding the key would need **a sender key per speaker**
(each speaker seals under its own key, handed to every member for opening; a listener has none to seal with), and the trees are not touched by it (relays carry sealed fragments).
That is a rework of `mediakey.go` and is **not** in this version (§11, open question 1).

## 7. Limits, and the receiver is the judge

Counted by the **receiver**, from its own injected clock, in bounded memory: at most **4096 counters** (call-events.md §3.2); a hand set of **32** per call at a host (§3.2); one roster per
call (at most 16 peers). A message that fails any step is dropped **without an answer**.

| What | Limit | Who counts |
|---|---|---|
| `hand` | 1 per 5 s per sender per room; 32 raised per call; sent only to hosts | the hosts' nodes; a non-host drops it |
| `give`, `take` | 10 per 10 s per sender | the issuer; every receiver counts the sender |
| `stage` | 5 per 10 s per sender **for a new `n`** (M5: the two repeats of a removal, §4.4, carry the same `n`, are **not counted** and are dropped by "`n` not above" without a counter); `n` in range (§4.1); 16 speakers; 1024 bytes; the issuer coalesces 500 ms | every receiver |
| on-sight, `sn`/`sr` answers | 1 per 10 s per member | the host's node |
| removal repeats | 3 per roster that removes | the issuer |
| any unit of a non-speaker in `stage` | dropped before reassembly: no buffer, no decryption, no counter beyond the one of the sender | the receiver |
| a whisper of a non-speaker in `stage` | dropped before step 2 of vwhisper.md §8; counts only the per-peer bucket | the target |
| stage mode | one per call | the receiver |

A modified listener that sends ten times the voice rate draws **nothing**: its units are dropped at the first check of §6.2 (the broadcaster is read before any buffering; the
signature is checked only for a broadcaster that is a speaker). A modified listener that sends ten times the `hand` rate draws at most the one bit and the one screen event at a host
that the rate allows, and others learn nothing.

## 8. Screen events

`callstage` (`group`, `room`, `callId`, `phase` = `mode` | `roster`, `mode`, `speakers` (node IDs), `epoch`) to every member's screen when a roster applies and **changed** something;
`callhand` (`group`, `room`, `callId`, `from`, `up`) to **hosts only**; and `callyou` (`group`, `room`, `callId`, `phase` = `given` | `taken` | `waiting`) to the member whose
state changed, so its screen can say it in words (`waiting` is §4.3's "waiting for the stage"). The screen shows a listener with a "listener" mark and a speaker as usual; it MUST NOT flash more than
3 times a second (call-events.md §9), shows a still version under `prefers-reduced-motion`, and the sound of "your hand was seen" and "you have the word" has its **own switch**.

## 9. Never in the log

The four kinds are **never** written to the conversation log, history, feed or search; after any of them is sent and accepted, the conversation log of every member is byte for byte what it
was (call-events.md §7). The roster and the hands are **not kept** after the call, not on disk, not in the node's store.

## 10. Registry rows, members, and the room switch

Registered types (call-events.md §3):

| Kind | Payload | Size | Rate | Who | Switch | Screen event |
|---|---|---|---|---|---|---|
| `hand` | `e`: `u` 0 or 1 | 512 | 1 per 5 s | member (to hosts only) | `stage` | `callhand` (hosts' nodes only) |
| `give` | `e`: `p` peer (43), `n` epoch | 512 | 10 per 10 s | host | `stage` | none |
| `take` | `e`: `p` peer (43), `n` epoch | 512 | 10 per 10 s | host | `stage` | none |
| `stage` | `e`: `n` epoch, `m` 0/1, `sp` ≤ 16 peers (43) | 1024 | 5 per 10 s | host | `stage` (**`m` = 1 only**) | `callstage`, `callyou` |

**The room switch `stage` and its own off (S-2).** The room switch `stage` (call-events.md §5) **allows** a stage; a switch that was never set is **on** (the mode is `open` until a host
switches it on, so "on" costs nothing). Two rules close the loop that an off switch would otherwise make:

1. A `stage` with **`m` = 0** is **exempt from step 7** of call-events.md §3.1 (the room switch cannot stop the message that ends the stage): it is judged by steps 1 to 6 and 8 only.
2. When a node applies a room setting that turns **`stage` off** (a moderator's `rcfg`, call-events.md §5), the node **itself** puts the call into `open` at once, without waiting for a `stage`
   message, clears the roster and the hands and tells its screen; and a `stage` with `m` = 1 is dropped while the switch is off (step 7 still applies to it).

Members of the call messages (call-events.md §1): **`sv`** (number, `1`): the node can judge and obey a stage (§6), announced in `call`/`alive` like `wv`; **`sn`** (number) and **`sr`**
(string, 11 characters): the epoch and the roster hash this node holds, in `alive` (§4.3); **`sm`** (number, `0` or `1`): the mode, in a **host's** `call`/`alive`, **accepted by a receiver only
from a sender that is a host by its own copy of the log** (a `sm` from anyone else is ignored whole, S-9a). The new kinds and members are ignored by an older reader (call-events.md §8).
`e` is read by exact key, as for every member. **(M8) Size:** the worst `alive` (with `sk`, `wk`, `dv`/`sl`, `s`, `sv`, `sn`, `sr`, `sm` and a `c` of 128 bytes) MUST stay at or below 1024 bytes; the implementation pins the number in a test (R55).

## 11. Open points for the owner

1. **Withhold the key (per-speaker sender keys)?** Cryptographic rather than checked. Cost: a rework of `mediakey.go` and of the older-node fallback. This version trusts the signature and the judge.
2. **May a room forbid older nodes** altogether (a stage needs `sv` from everybody), so they are not even listeners without a key (§6.3)?
3. **No host in the call:** the roster stands (this document), or the stage falls back to `open` after N minutes, or the room is muted?
4. **Streams of listeners:** this document **decides**: refused for a listener in `stage` and cut by every receiver (§6.2 item 1). The only open part is whether a listener may be **allowed a
   stream by a hand** (a roster entry of a second kind) in a later version.
5. **Whisper in `stage`:** this document **decides** that a listener's whisper is refused by the target (§6.2 item 2) and a speaker may whisper. The owner decides only whether that should be **relaxed** (for example, a whisper to a host).
6. **Co-hosts:** only the starter and the moderators of the group are hosts. A host named by the starter for one call only needs a signed grant (more state, a longer security review).
7. **Who sees hands:** hosts only, **on the wire too** (§3.1). Should listeners see how many hands are raised?
8. **In `stage`, a member without a signing key, a key exchange key or `sv`** (an older node, or a modified client that sends none): this document **keeps it out of the new key and silent, at the start of the stage and after it alike**, and the host's screen names it with a "remove" button, no timeout (§6.3, the TEO's decision of order 748). Alternatives:
   refuse it entry to a call in `stage` (a host can do it by removal), or end the stage (rejected: it is the bypass S-1).
9. **May a moderator override the starter's roster?** This document: a moderator moves the epoch by at most 16 and never lowers the starter's roster of the same epoch; the starter always steps over (§4.1).

## 12. Overlaps with other tasks

Files the implementation will touch that others are changing (AVA-1 `1957dfd7`, BOOTH-1 later, REWIND, VWHISPER): `internal/v2/app/groupcall.go` (the `fogcall2` switch and `alive`),
`internal/services/call/manager_media.go` (`PublishAudio`, one gate beside `whispering`), `internal/services/call/mediakey.go` (`signersLocked`/`rekeyTickLocked`: the stage keeps the call signed, §6.3; CALL-SIGN-1 owns the receiver's own signer map, which STAGE only uses),
`internal/services/call/media/dispatcher.go` and the relay (`authenticateUnit`, the check before `reasm.add`), `manager_streams.go` (a listener's stream start), `lib/callevents.js`,
`lib/stores/call.store.js`, `CallStage.svelte`, `i18n/ns/call.js`, and `vwhisper.md` §8 step 2 (add-only). Part 1 keeps to one new package for the stage state (`call/stage`), one gate in the call
manager, one row each in `groupcall.go` and `callevents.js`, and takes CallStage.svelte last, after AVA-1 and BOOTH-1 are merged.

## 13. The tests this document needs

R1–R46 are listed in `reports/MSG-STAGE-1-spec.md` and R47–R55 in its third review (R47 a claimed starter, R48 the second device of a host, R49 an old coordinator, R50 the switch window, R51 the life of `signedOnly`, R52 three changes in 10 s, R53 a late node with 16 speakers, R54 no buffer in the hold, R55 the size of the worst `alive`) (a plan, red first, one per row of its threat table and one per finding of the second review). Every one of them needs its own injected clock and forged nodes, as in
VWHISPER-1. The vectors (the bytes of a roster and of its hash) go to `vectors/stage.json` with the implementation.
