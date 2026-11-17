# Stage: speakers and listeners in a voice room (stage)

Status: **draft 1, specification before code** (MSG-STAGE-1, part 1). Part 2 (watching together) and part 3
(4K60 for viewers) are separate documents and are not in this one. This document is **application layer**: it adds
no frame, no proto field and no wire number; it rides in the call announcement of
[call-events.md](call-events.md) and in the media dispatcher of the call service.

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

The one property this document exists for: **a listener cannot be heard, not even by a modified client.** The
sender's screen and the sender's core stop its microphone (§6.1), but those are courtesies; the **receiver** is
the judge (§6.2): a node that is in the call drops the voice of every member who is not a speaker, and a relay
need not carry it. A listener that is silenced only by its own screen is not silenced.

## 2. Terms

| Term | Meaning |
|---|---|
| mode | `open` (the call as it is today: everyone with the right to speak is heard) or `stage` (§1) |
| host | the **starter** of the call, or a **moderator** of the room (call-events.md §3: a member for whom the room's rights say *moderate*, read by the receiver from **its own copy of the group log**, at every use). The coordinator of the call is **not** a host because it is the coordinator (§5) |
| speaker | a member whom a host named in the roster, or a host (a host is always a speaker while in `stage`) |
| listener | every other member of the call |
| roster | the call's stage state: `n` (epoch), mode and the list of speakers, issued only by a host (§4) |
| hand | a listener's request for the word: one bit per member, held by the receivers (§3.2) |
| call peer | the device that is in the call (a `PeerID` of the call service); an **account** is a node ID of the group. The roster names call peers; the receiver maps a peer to its account by the announcements of the call (vwhisper.md §14 item 2 has the same mapping) |

## 3. Events

All four are **ephemeral events** of the registry of call-events.md §3, judged by steps 1 to 8 of §3.1, never in the
log (§9). They are rows to add to that registry; the full text of the rows is in §10.

### 3.1 `hand` (a listener raises or lowers a hand)

`{"v":1,"k":"hand","g":..,"r":..,"c":..,"e":{"u":1}}`: `e.u` is `1` (raise) or `0` (lower). Who: `member` who is in the
call. Rate: 1 per 5 s per sender per room. Size 512. Receiver: sets or clears one bit for the sender in the call's
**hand set** (§3.2); an `hand` while the mode is `open` is accepted and **kept** (so a member who raises a hand while
the host is switching on the stage is not lost), but gives no screen event unless the receiver is a host.
Screen event `callhand` (`group`, `room`, `callId`, `from`, `up`), given **only to a host's node**; a listener's node
does not learn who else raised a hand (§7, privacy).

### 3.2 The hand set (bounded memory)

A receiver keeps for each call at most **32** raised hands, and for each hand only the sender's peer and the time the
**receiver** saw it (the order of the queue is the order of arrival at the host's own node, never a time the sender
wrote: there is no time in the message). A 33rd raise is dropped. A hand is cleared by: `hand` with `u`=0, the sender
leaving the call or being removed, the sender being **given the word** (§3.3), a revoke (§3.4), the end of the call,
and **180 s** after it was raised without an answer (the member's screen may raise it again). Only the hosts' nodes
act on the queue; a non-host node keeps just the bit of its **own** hand to show the user.

### 3.3 `give` (a host gives the word)

`{"v":1,"k":"give","g":..,"r":..,"c":..,"e":{"p":"<peer>","n":<epoch>}}`. Who: `host`. `e.p` is the call peer named
(base64url, 43 characters), `e.n` the epoch the host believes is current (§4). Rate: 10 per 10 s per sender. Size 512.
Effect: `give` is a **request** from a moderator to the issuer of rosters (§4.1); it changes nothing by itself. A receiver that is
not the issuer ignores it (no state, no event). The issuer, when the sender is a host now and `e.p` is a member announced in the call,
builds the next roster with `e.p` added (at most 16 speakers) and sends it as a `stage` (§3.5). The starter, being the issuer, does not
send `give`: it sends `stage`.

### 3.4 `take` (a host takes the word back)

Same shape as `give` with `k` = `take`. Effect: the named speaker leaves the roster. A host cannot `take` from the
**starter**; the starter's own word is taken only by the starter (`take` naming itself), or by leaving. `take` of a peer
that is not a speaker is ignored.

### 3.5 `stage` (the roster)

`{"v":1,"k":"stage","g":..,"r":..,"c":..,"e":{"n":<epoch>,"m":0|1,"sp":["<peer>",...]}}`. Who: `host`. `e.n` a number
(1 .. 2^31-1), `e.m` the mode (`0` open, `1` stage), `e.sp` at most **16** peers, base64url, 43 characters each (so the
message stays under 1024 bytes: 16 × 46 = 736 plus the frame). Rate: 5 per 10 s per sender per room (a roster is sent
on a change and on sight, §4.3). Size 1024. This is the **only** message that changes what a receiver judges (§6.2);
`give`, `take` and `hand` change nothing by themselves.

The receiver applies a `stage` only if **all** hold: the sender is a host **now** by the receiver's own copy of the
group log, and is in the call (it announced itself); `e.n` is greater than the epoch the receiver holds for this
call; every peer of `e.sp` is a member announced in the call, and `sp` has no duplicates; and the mode is the
host's to set (a mode switch to `stage` needs the room's rights to say *moderate* **and** the call to be able to enforce it, §6.3).
Otherwise it is dropped whole. When it applies, the receiver replaces its roster by it, clears the hands of the
peers of `sp`, and gives its screen `callstage` (§8).

Two hosts that issue at once produce two rosters with the same `n`: the receiver keeps **the one it saw first** and
drops the other, and the issuer rule of §4.1 makes this rare; the next `n` of either host settles it (§4.1).

## 4. The roster and its epoch

The roster is `{n, m, sp[]}`. A receiver that never saw one is in **`open`** with `n` = 0. `n` only grows. The
roster of a call is dropped with the call.

### 4.1 The issuer

To make one issuer of rosters at a time, a **host's node** that wants a change sends the `stage` itself if it is
the **starter**; a **moderator's** node sends `give`/`take` to the starter if the starter is in the call, and sends the
`stage` itself only when the starter is not in the call (it **left**, or its `alive` is older than 150 s). The starter's
node, on a `give`/`take` from a moderator, applies the checks of §3.3 and sends the `stage` with `n` + 1. The
**coordinator is not the issuer** (it is a role of the election of the call, which any member can win; the
authority of the stage is the group's rights, not the election). A `give`/`take` whose `e.n` is older than the
issuer's current epoch is answered by nothing, and the sender learns the new roster from the next `stage`.

### 4.2 The starter leaves: transfer of the host

The **starter** is a host for as long as it is in the call. When it is not in the call, the hosts are the
**moderators** that are, and the first of them that sees the starter gone (no `alive` for 150 s, or `leave`) is the
issuer (the one with the smallest account ID if two see it at once; the `n` rule of §3.5 settles the rest). When
the starter **comes back** it is the issuer again and its first roster has `n` greater than any it has heard. If
**no host is in the call**, the roster stands as it was: speakers keep the word and nobody can give or take it
until a host enters (§11, open question 3); the receivers **never** fall back to `open` by themselves, so that a
host leaving cannot open the microphones of a room the host closed.

### 4.3 Late entry and restart

A node that enters the call, or restarts in it, has `n` = 0 and treats the mode as `open`, so it would hear and
accept every voice. That gap is closed by two announcements, both **from a host**:

1. **On sight.** When a host's node sees an account announce itself in the call for the first time and the call is in
   `stage`, it sends that account the current `stage`.
2. **In every `alive`.** Every member's `alive` carries **`sn`**, the epoch it holds (§10). A host that sees a member's
   `sn` below its own sends that member the current `stage` (at most **1 per 10 s per member**).

A receiver does **not** judge voice before it has heard the roster **while the call is known to be in `stage`**: a
node that enters a call whose `call`/`alive` of a host carries `sm` = 1 (the mode, §10) holds the voice of everyone
but the hosts it can name until it has a roster (at most **10 s**); after that it judges by `n` = 0 and `open` (§6.3
says why a stage that cannot reach a member is switched off, not trusted).

## 5. Who decides what

| Decision | Who | How the receiver checks |
|---|---|---|
| switch the mode | a host | the `stage` has `m` = 1 and the sender is a host now |
| name a speaker | the issuer (§4.1) | the `stage` names it and passes §3.5 |
| take the word | the issuer, or the speaker itself | the speaker's own `take` is applied by its node first |
| raise a hand | a member | a bit in the hand set |
| be the coordinator | the election of the call | not a stage right: the coordinator builds the tree and the media key and **has no say** in the roster |
| remove a member from the call | a host (services.md §9) | unchanged by this document |

The rights are read **at every use**, from the receiver's own copy of the group log. A moderator who loses `Manage`
loses the stage at the next message of theirs; a roster they issued before **stays** until a host replaces it.

## 6. The three places where the word is enforced

### 6.1 The sender's core (one road of the microphone)

`PublishAudio` is the one road of the local microphone into the room (vwhisper.md §7.1). In `stage` and when the local
node is **not** a speaker: the core **drops the payload** (it does not send silence frames; sending nothing is the
point: a listener is not heard and is not seen speaking), `SetVADState` and `OnActiveSpeaker` report "not speaking"
for the local node whatever the page does, and a screen share or camera of a listener is refused by the core
(`StartStream` has the same gate; see §11, open question 4). A page cannot reopen the road: the gate is a state of
the call manager, set by the node when it applies a roster, like `SetWhispering`.

### 6.2 The receiver's dispatcher (the judge)

In `stage`, a node **drops** every unit of voice whose broadcaster is not in the roster's speakers, **after
the unit's authentication and before it is played, mixed, counted as active speaker or forwarded for the screen**. Because
the unit is checked against the sender's call signature (§6.3), a modified listener cannot claim to be a speaker:
its own units are signed with its own key and its broadcaster field is its own ID; a unit claiming a speaker's
ID fails the signature. The same node counts nothing for it in the speaking indicator, and shows nothing.

A **relay** (a node in the voice tree that forwards sealed fragments) SHOULD drop a unit whose broadcaster
(a field of the clear header, [media dispatcher]) is not a speaker **before** it forwards it, to save the
tree's bandwidth; the relay is **not** the judge, and a relay that does not (an older node) changes nothing for the
receivers, who drop it themselves. A relay MUST NOT decrypt anything for this.

The drop is **silent**: no answer, no event, no time difference (AD20, vwhisper.md §8): the listener cannot learn
whether it was heard.

### 6.3 What the receiver needs: signed units

The judge of §6.2 works only if a receiver can tell **who sealed** a unit. The shared media key cannot (any member
can seal under it, mediakey.go header). The call service has the answer already: when **every** member's join
carries a per-call signing key, the coordinator names the signers with the media key, and every unit under it ends with
its sender's signature, checked against the broadcaster's key (`media.VerifyUnitPayload`). **The stage is switched on only in a signed
call.** Therefore:

- A host's node MUST refuse to send a `stage` with `m` = 1 unless it knows that **every** member of the call announced
  `sv` (§10) and the call is in the signed mode (`room.mediaKeySigners` non-nil). The screen says why in words (the words belong to the screen).
- A member without `sv` (an older node) **joins** a call that is in `stage` as a listener: the new nodes drop its voice (it is not a speaker),
  it **hears** everything as before, and it **shows** itself as speaking on its own screen. It cannot be a speaker. An older
  node **in the tree** forwards what it is given (§6.2), and may forward a listener's units; the new receivers drop them.
- If a member **without** a signing key enters a call that is in `stage` (a node with `unsignedNode`, or a first-version
  node), the coordinator **ends the stage** (the signed mode is gone, and no receiver could tell who sealed what): a host's
  node sends `stage` `m` = 0 and the screen says that the stage is over and why. An older node can therefore end a
  stage by joining it; that is a loss of a mode, not of confidentiality, and §11 asks whether the room may forbid older nodes instead.

The **media key is not withheld from listeners** in this version: a listener must **decrypt** the speakers, and the
call's media key is one symmetric key for sealing and for opening, so a listener who can hear can also seal; what stops
it being heard is the signature and the judge, not secrecy of a key. Withholding the key would need **a sender key per
speaker** (each speaker seals under its own key, handed to every member for opening; a listener has none to seal with),
and the trees are not touched by it (relays carry sealed fragments). That is a rework of `mediakey.go` (rotation on every
change of the roster, one more key per speaker, the cost of the older-node fallback) and is **not** in this version
(§11, open question 1).

## 7. Limits, and the receiver is the judge

Counted by the **receiver**, from its own injected clock, in bounded memory: at most **4096 counters** (call-events.md §3.2); a hand set of
**32** per call (§3.2); one roster per call (a roster is at most 16 peers). A message that fails any step is dropped **without an answer**.

| What | Limit | Who counts |
|---|---|---|
| `hand` | 1 per 5 s per sender per room; 32 raised per call | every receiver; the hosts' nodes act |
| `give`, `take` | 10 per 10 s per sender | the issuer; every receiver counts the sender |
| `stage` | 5 per 10 s per sender; `n` must grow; 16 speakers; 1024 bytes | every receiver |
| on-sight and `sn` answers | 1 per 10 s per member | the host's node |
| voice of a non-speaker in `stage` | dropped, no buffer kept, no counter beyond the one of the sender | the receiver, **before any buffer** |
| stage mode | one per call | the receiver |

A modified listener that sends ten times the voice rate draws **nothing**: its units are dropped at the first check
of §6.2 (cheapest first: the broadcaster is read before any decryption; the signature is checked only for a
broadcaster that is a speaker). A modified listener that sends ten times the `hand` rate draws at most the one
bit and the one screen event of the host that the rate allows.

## 8. Screen events

`callstage` (`group`, `room`, `callId`, `phase` = `mode` | `roster`, `mode`, `speakers` (node IDs), `epoch`) to every member's
screen when a roster applies and **changed** something; `callhand` (`group`, `room`, `callId`, `from`, `up`) to **hosts only**; and
`callyou` (`group`, `room`, `callId`, `phase` = `given` | `taken`) to the member whose state changed, so its screen can say it in words. The
screen shows a listener with a "listener" mark and a speaker as usual; it MUST NOT flash more than 3 times a second (call-events.md
§9), shows a still version under `prefers-reduced-motion`, and the sound of "your hand was seen" and "you have the word" has its **own switch**.

## 9. Never in the log

The four kinds are **never** written to the conversation log, history, feed or search; after any of them is sent and accepted, the
conversation log of every member is byte for byte what it was (call-events.md §7). The roster and the hands are **not kept** after
the call, not on disk, not in the node's store.

## 10. Registry rows and members to add (call-events.md)

Registered types (call-events.md §3):

| Kind | Payload | Size | Rate | Who | Switch | Screen event |
|---|---|---|---|---|---|---|
| `hand` | `e`: `u` 0 or 1 | 512 | 1 per 5 s | member | `stage` | `callhand` (hosts' nodes only) |
| `give` | `e`: `p` peer (43), `n` epoch | 512 | 10 per 10 s | host | `stage` | none |
| `take` | `e`: `p` peer (43), `n` epoch | 512 | 10 per 10 s | host | `stage` | none |
| `stage` | `e`: `n` epoch, `m` 0/1, `sp` ≤ 16 peers (43) | 1024 | 5 per 10 s | host | `stage` | `callstage`, `callyou` |

The **switch `stage`** is the room switch (call-events.md §5) that **allows** a stage in the room; a moderator turns it off, and a call
that is in `stage` when it is turned off goes back to `open` (a `stage` with `m` = 0 from a host). A switch that was never set is **on**
(the mode is `open` until a host switches it on, so "on" costs nothing).

Members of the call messages (call-events.md §1): **`sv`** (number, `1`): the node can judge and obey a stage (§6), announced in `call`/`alive`
like `wv`; **`sn`** (number): the epoch this node holds, in `alive`; **`sm`** (number, `0` or `1`): the mode, in a **host's** `call`/`alive`.
The new kinds and members are ignored by an older reader (call-events.md §8). `e` is read by exact key, as for every member.

## 11. Open points for the owner

1. **Withhold the key (per-speaker sender keys)?** Cryptographic rather than checked: a listener has no key that opens as a speaker. Cost: a rework of
   `mediakey.go` and of the older-node fallback. This version trusts the signature and the judge.
2. **May a room forbid older nodes** (a stage needs `sv` from everybody), instead of an older node ending the stage by joining (§6.3)?
3. **No host in the call:** the roster stands (this document), or the stage falls back to `open` after N minutes, or the room is muted?
4. **Streams (screen, camera) of listeners** in `stage`: refused (this document, §6.1), or allowed on a hand?
5. **Whisper in `stage`:** a listener's whisper is a direct datagram that bypasses the microphone road. This document **refuses a whisper from a
   listener** (the whisper's target applies the stage like any receiver, vwhisper.md §8 item 2: "the speaker is a speaker in the roster"),
   and a speaker may whisper. Is that the wish?
6. **Co-hosts:** only the starter and the moderators of the group are hosts. A host named by the starter for one call only needs a signed
   grant (more state, a longer security review).
7. **Who sees hands:** hosts only (this document). Should listeners see how many hands are raised?

## 12. Overlaps with other tasks

Files the implementation will touch that others are changing (AVA-1 `1957dfd7`, BOOTH-1 later, REWIND, VWHISPER): `internal/v2/app/groupcall.go`
(the `fogcall2` switch and `alive`), `internal/services/call/manager_media.go` (`PublishAudio`, one gate beside `whispering`),
`internal/services/call/media/dispatcher.go` and the relay (`authenticateUnit`), `lib/callevents.js`, `lib/stores/call.store.js`,
`CallStage.svelte`, `i18n/ns/call.js`. Part 1 keeps to one new file for the stage state (`call/stage`), one gate in the call manager, one row each in
`groupcall.go` and `callevents.js`, and takes CallStage.svelte last, after AVA-1 and BOOTH-1 are merged.

## 13. The tests this document needs

R1–R30 are listed in `reports/MSG-STAGE-1-spec.md` (a plan, red first, one per row of its threat table). The vectors (a roster's bytes) go to
`vectors/stage.json` with the implementation.
