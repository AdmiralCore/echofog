# Call events: the registry of ephemeral events of a call

Status: **application-layer format, version 1** (CALL-EVENTS-1). This document defines the channel
that the group and room calls use to tell their members something that is true for a moment: a
throw at the speaker ([MSG-FUN-7]), and the events of later features (drawings over a stream,
running comments, dice, photo booth). It is not a layer of the wire protocol: it rides in the call
announcement that already exists, and adds no proto field, frame or number.

An **ephemeral event** is about the call that is going on. It is never a message of a chat: it is
not written to the conversation log (`convlog`), not shown in a history or a feed, not found by a
search, and not kept after the call. A member that was not in the call when it was sent never sees
it.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted
as described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. The channel

A call announcement is a chat/2 personal message to one member ([services.md](services.md) §4.3)
whose `metadata` is the text `fogcall2:` followed by one JSON object:

```json
{"v":1,"k":"throw","g":"<group>","r":"<room>","c":"<call id>","t":"tomato","p":"<peer id hex>"}
```

| Member | Type | Meaning |
|---|---|---|
| `v` | number | version, MUST be `1`; anything else is dropped |
| `k` | string | the kind: a lifecycle kind (§2) or an event type of the registry (§3) |
| `g`, `r` | string | the group and the voice room; `r` is empty for the call of a group |
| `c` | string | the call id, at most 128 bytes |
| `t`, `p` | string | members of the `throw` type (§3) |
| `x` | boolean | the legacy room switch of throws (§5) |
| `s` | object | room switches, name → boolean (§5) |
| `e` | object | the payload of a type that has more than `t` and `p` (§3) |
| `dv` | number | the door's version, `1` (`call`, `alive`; [services.md](services.md) §9.4) |
| `sl` | string | the door's salt, 32 hex characters (`call`, `alive`) |
| `kp` | string | the knocker's device ID, 64 hex characters (`knock`) |
| `ch` | string | the coordinator's challenge, 32 hex characters, or 96 per offer (issuer ‖ challenge), at most 4 offers (`knock`) |
| `tk` | string | a door ticket, base64url without padding, at most 540 characters (`admit`) |
| `wv` | number | the version of whisper the member can receive, `1` (`call`, `alive`; [vwhisper.md](vwhisper.md) §4, MSG-VWHISPER-1) |
| `wk` | string | the member's per-call whisper key, base64url without padding, 43 characters (`call`, `alive`; present with `wv`; vwhisper.md §4) |
| `sk` | string | the member's own per-call signing key for media units, an Ed25519 public key, base64url without padding, 43 characters (`call`, `alive`; §2.2, CALL-SIGN-1) |
| `sv` | number | the node can judge and obey a stage, `1` (`call`, `alive`; [stage.md](stage.md) §10, MSG-STAGE-1) |
| `sn` | number | the stage epoch this node holds (`alive`; stage.md §4.3) |
| `sm` | number | the stage mode, `0` or `1` (a host's `call`, `alive`; accepted only from a sender that is a host by the receiver's own copy of the group log; stage.md §4.3, §10) |
| `sr` | string | the first 8 bytes of SHA-256 of the canonical roster, base64url, 11 characters (`alive`; stage.md §4.3) |
| `ag` | number | the age of the room in seconds by the count of the announcer, an integer 0..86400 (`call`, `alive`; §2.3) |
| `lv` | boolean | the room is live (`call`, `alive`; §2.3) |
| `nm` | number | how many are in the room by the count of the announcer, an integer 0..256 (`call`, `alive`; §2.3) |
| `nc` | string | a nonce of 8 random bytes, base64url without padding, 11 characters, canonical (`call`, `alive`; §2.3) |

- The whole `metadata` MUST NOT exceed 1024 bytes, and a type MAY set a smaller limit (§3). A
  longer message is dropped before it is parsed.
- chat/2 has already sealed and authenticated the message: the sender is an authenticated account
  (its node ID), never a name inside the JSON.
- **A key must be written exactly as in the table.** Go's `encoding/json` reads object keys without
  regard to case, so a decoder into a struct would take `Tk` for `tk` and `D` for `d`; a reader MUST
  read members from a map by their exact key, and a message with a known member under another
  spelling (`Tk`, `DV`) is dropped whole. The registry holds no two members that differ only by case.
- A member the reader does not know is ignored. A kind the reader does not know is ignored whole.
  Neither is an error and neither is shown.

## 2. Lifecycle kinds

`call`, `alive`, `end` and `leave` start, keep, close and leave a call. They are not ephemeral
events and are not part of the registry; they are listed here because the registry depends on them:

- `alive` is repeated by every member in the call about every 45 seconds, and a call nobody
  announced for 150 seconds is over. The set of members *in the call* is the set of accounts that
  announced it, `call` and `alive` included, and did not `leave`.
- `call` and `alive` MAY carry `s` (§5).
- `enter` says that the sender enters a voice channel: `g` and `r`, and no `c` (a message with `c`, or
  without `r`, is dropped). A member that is in a call of that room answers with an `alive` at once
  (§2.3). Who enters waits up to 1.5 seconds for a room before it makes one
  (§2.4).
- The `call` that makes a room and `enter` go into the queue of each member for the space, as a letter to
  a member ([services.md](services.md) §4.2.2); to a member whose log records name no queue, and when no
  anchor takes the letter, they go over chat/2. The `alive` of a live room (`lv`) goes only to members that
  hold a session with the sender; into queues it goes as §2.3 says.
- A letter about a room that its anchor stored more than 60 seconds ago is dropped.

### 2.2 The signing key of a member (`sk`)

A call whose media key names signers ([services.md](services.md) §9.2; security.md §4.26) signs every unit with the
sender's per-call Ed25519 key, and a receiver checks the signature against the key the media key's list names for the
unit's broadcaster. A coordinator is only a member, and the list is its word: a modified coordinator could name its
own key for another member and have its units played as that member's voice. `sk` closes that, with no new
cryptography:

1. **Announce.** A member that signs units MUST put its own per-call signing public key in `sk` in every `call` and
   `alive` it sends for the call. It is the key it puts in its join (`JoinPayload.SK`). A member that signs nothing
   leaves `sk` out.
2. **Keep.** A receiver keeps, per call, a map "account that sent the announcement → `sk`". The account is the
   authenticated sender of the chat/2 message (§1), never a name inside the JSON, so a member can announce a key for
   itself only. The key of the announcement with the greatest sender timestamp counts, never the latest to arrive; an
   announcement with a malformed `sk` (not 43 characters of base64url that decode to 32 bytes) changes nothing; a
   **newer** announcement without `sk` removes the key (the member came back as a build that does not sign). A `leave`
   removes the member's key. At most 512 keys are kept per call (the bound of `wk`).
3. **Check.** A receiver takes an entry of the media key's list only if the key named for that member is the key the
   member announced. An entry that names **another** key is dropped; the receiver then plays no unit of that
   broadcaster (neither the lie nor the member's own, since it cannot tell which is which), counts one mismatch, and the
   call report shows that the coordinator named a key that is not the member's own. The rest of the list is kept.
   The check is made again when an announcement arrives after the media key (an `alive` can follow the key by up to
   about 45 s; the check of one call runs at most four times a second, and one that was held back still runs), so the order of the two does not matter. Where the books hold more than one call under an id (a member announcing a known id in another room), every one is read and the newest announcement of a member wins.
4. **No announcement.** A member that announced no key is an older node. In an ordinary call its entry stays as the
   coordinator named it (as before CALL-SIGN-1). In a call that needs signatures (the stage of
   MSG-STAGE-1) the member is **without voice** until it announces (fail closed), and so is any unit that opened under
   the room key, the key before the newest, or a media key with no list: the check is made against the key a unit
   opened with, not against the presence of a list.
5. **Own key.** A node knows its own key: an entry for itself that differs from it is wrong.
6. **One key per account.** The map is by account, and a call has one signing key per account: two devices of the same
   account in one call would overwrite each other's key and each would be called wrong by the other. A call takes one
   device of an account at a time. A call peer whose account the node cannot tell yet (no call/2 stream and no card) is
   unknown, as in item 4, until it can. A member that left may be revived for a moment by a late older announcement; its
   next announcement settles it.

An older reader ignores `sk` (§8), and a call with an older member works as it did (item 4), without the protection
for that member. `sk` adds 51 bytes to an `alive`; the 1024 bytes of §1 hold with every optional member present.
Nothing else changes: no frame, no proto field, no vector.

### 2.1 Door kinds

`knock`, `knockcancel` and `admit` are the kinds of the door of a voice room (services.md §9.4). They are
**not** ephemeral events of the registry of §3 (they are not decorations, and they have a meaning for the
coordinator of the call), and they are not lifecycle kinds that start, keep or close a call. They have their
own rules here, and §3.1 applies to them as stated:

| Kind | Decoder | Size | Rate and memory | Who | Switch | Screen event |
|---|---|---|---|---|---|---|
| `knock` | `kp` (64 hex), `ch` (32 hex, or 96 per offer, at most 4) | 1024 | §9.4.7: 1 per 20 s per knocker per room, 16 waiting per call, 8 per second per node | `knocker` | none | `calldoor` (`phase` `knock`) to the opener |
| `knockcancel` | none | 1024 | creates no state unless it matches a waiting knock | `knocker` | none | `calldoor` (`phase` `cancel`) to the opener |
| `admit` | `tk` (base64url, at most 540) | 1024 (the largest is 759) | one per knock; a knocker accepts one only for its own waiting knock | `opener`: the starter of the call, or a member for whom the group's right **`Manage`** holds by this node's copy of the group log | none: **the door is not a room switch**, and the names `door` and `knock` are reserved (§5) | `calldoor` (`phase` `admitted`) to the knocker |

- **Who.** `knocker` is a member of the group with the right to speak in the room who has **not**
  announced itself in the call: the rule of §3.1 item 6 ("a `member` MUST have announced itself") does not
  apply to it. `opener` is a starter or a moderator; the **moderator** of §3 (a member for whom the room's
  rights say *moderate*) and the **`Manage`** holder of the door are the same right: the door reads it from
  the coordinator's or the opener's own copy of the group log.
- **No room check for the call of a group.** §3.1 item 4 ("the room named by `r` exists and is a voice
  room") applies when `r` is not empty; for the call of a group `r` is empty and the check is that the
  group exists.
- **Counters.** The door's rates are counted at the receiver (the node that acts on the knock) in
  **their own buckets, outside the 4096 counters of §3.2**: 8 knock messages per second per node, a
  queue of 16 per call, at most 256 distinct knockers remembered for the 20 s rate. The limits of the
  call layer (`door_ask` per account and per device, services.md §9.4.5) are not events and are counted by
  the coordinator.
- **Never in the log.** The three kinds are never written to the conversation log (§7).
- A refusal of any step is silence (services.md §9.4.8): no answer, no event.

### 2.3 A live room (`ag`, `lv`, `nm`, `nc`)

`ag` is how long the room has existed, in seconds: a duration counted by whoever announces it, never a
time of day, so that clocks that differ do not matter. `lv` says that the room is live. They serve the
merging of two rooms that were made in one voice channel.

- A message with `ag` above 86400, or with `ag` that is not a non-negative integer, or with `lv` that is
  not a boolean, is dropped whole.
- An announcement without `ag` is of the old kind: it is read as before and takes no part in merging.
- `nm` above 256, below 0 or not an integer, and `nc` of another form, drop the message whole. An
  announcement of a room with a `nc` that was already seen with the same `c` is dropped.
- A live room is announced with a new `nc` each time:
  - about every 20 seconds over their sessions to those in it, by whoever started it, and by the others
    when 25 seconds passed without an announcement;
  - about every 5 minutes into the queues of the members that are seen in the network (a session, or a
    letter of theirs stored lately) and are not in it: by whoever started it while that one is in it, else by
    the member in it with the lowest node ID. Each judges by who it knows to be in the room; the
    announcements heard over sessions do not put the letters off;
  - into the queue of who sent `enter`, at once, at most once in 2 seconds per room and asker.
- A live room that was told of by letter is kept for 11 minutes without an announcement; any other call for
  150 seconds. A live room that a node is not in counts as gone when it has not been heard of for 60 seconds
  and that node enters the channel (it asks again), or for 6 minutes and another room is announced.
- No member carries a signature of its own. Inside a space the authenticity of the sender comes from the
  letter that carries the announcement ([services.md](services.md) §4.2.2).
- A room with a door takes no part in merging.

### 2.4 Two rooms of one channel

An announcement of a second live room of a channel is judged only when it came in the letter of a member;
over chat/2 it changes nothing. The announcer needs no right over the room that is going on: it is a member
with the voice right that is in the room it announces. A room that was heard of before cannot have aged
faster than the receiver's clock: a claim above the age first heard plus the time since, plus 30 seconds, is
not counted. The first claim is believed.

| Ours and theirs | Result |
|---|---|
| both older than 120 s | nobody moves; who is in ours is told of the other |
| ages differ by more than 10 s | the younger moves to the older |
| otherwise | the room whose SHA-256 of `c` is greater moves to the other |

A node that moved out of a room does not move back into it.

## 3. The registry

Every ephemeral event type is one entry of the registry. An implementation MUST NOT handle an
event outside it, and a type has nothing but the following, all set in one place:

| Field | Meaning |
|---|---|
| kind | the value of `k` on the wire |
| decoder | reads and checks the payload; a payload it refuses is dropped |
| size | the largest `metadata` this type accepts, at most 1024 bytes |
| rate | how many events one sender may send in one room in a window: `burst` per `window` |
| who | who may send it: `member` (anyone in the call), `host` (who started the call, or a moderator of the room), `moderator` (a moderator of the room); the door's kinds (§2.1) add `knocker` and `opener` |
| switch | the room switch that turns the type off (§5), or none |
| never in the log | MUST be set: the type is never written to the conversation log (§7) |
| screen event | the event the node gives its screen when it accepts one |

Registered types:

| Kind | Payload | Size | Rate | Who | Switch | Screen event |
|---|---|---|---|---|---|---|
| `throw` | `t` one of `tomato`, `heart`, `confetti`, `slipper`; `p` a 32-byte peer ID in hex | 1024 | 1 per 3 s | member | `throw` | `callthrow` |
| `scrawl` | `e`: `w` 1..3, `p` at most 24 points ([call-scrawls.md](call-scrawls.md)) | 512 | 5 per 1 s | member | `scrawl` | `callscrawl` |
| `danmaku` | `e`: `text` 1..60 characters, `tone` ([call-danmaku.md](call-danmaku.md)) | 512 | 1 per 2 s | member | `danmaku` | `calldanmaku` |
| `dice` | `e`: `ph` one of `open`, `commit`, `close`, `reveal` ([dice.md](dice.md)) | 1024 | 10 per 10 s | member | `dice` | `calldice` |
| `clip` | `e`: `s` the stream's ID 1..64, `n` seconds 1..30 ([rewind.md](rewind.md)) | 1024 | 1 per 5 s | member | `clip` | `callclip` |
| `snap` | `e`: `n` the number of tiles in the snapshot, 1..36 ([photobooth.md](photobooth.md)) | 512 | 1 per 10 s | member | `snap` | `callsnap` |
| `hand` | `e`: `u` 0 or 1 ([stage.md](stage.md) §3.1) | 512 | 1 per 5 s | member; sent **only to hosts**, and a receiver that is not a host drops it | `stage` | `callhand` (hosts' nodes only) |
| `give` | `e`: `p` peer (43), `n` epoch (stage.md §3.3) | 512 | 10 per 10 s | host | `stage` | none |
| `take` | `e`: `p` peer (43), `n` epoch (stage.md §3.4) | 512 | 10 per 10 s | host | `stage` | none |
| `stage` | `e`: `n` epoch, `m` 0/1, `sp` at most 16 peers (stage.md §3.5) | 1024 | 5 per 10 s | host | `stage` (for `m` = 1 only; `m` = 0 is exempt from step 7 of §3.1) | `callstage`, `callyou` |

The switch of `clip` is the one switch that guards more than a decoration: the viewer's node reads it at every
export of a clip and refuses in the core ([rewind.md](rewind.md) §5).

A later type adds a row here, a decoder, and its tests; it adds no other branch to the node.

A type MAY be **stateful**: it has one more entry, a handler that the receiver calls after step 8 instead of
giving the screen the event at once. The handler keeps its own state in bounded memory, forgets it with the call
(and when the room's switch of the type changes), and gives the screen the events it decides on; a stateful type is
still judged by steps 1 to 8, still never written to the log (§7), and still ignored by an older reader (§8).
`dice` is the first: a roll is a state machine of the receiver (dice.md §6), not one event of one sender. The
rate of `dice` is the rate of steps 1 to 8 only; dice.md adds its own limits (one open per sender per 10 s, two
rolls at a time in a room) that its handler checks.

### 3.1 What a receiver does with an event

The receiver is the judge: the sender may be modified, so every limit is checked by the node that
receives the event, and an event that fails any step is **dropped without an answer** (a refusal
tells a modified client what to adjust). In order:

1. the message is a `fogcall2:` message, no longer than the type's size, and a JSON object with
   `v` = 1;
2. `k` is in the registry; otherwise it is ignored;
3. the sender is an authenticated account that is a member of the group, is not blocked, and has
   the right to call (and to speak in the room) in it;
4. the room named by `r` exists and is a voice room (when `r` is empty, the call of a group: the group
   exists), and the call `c` is the call this node knows in it;
5. the decoder accepts the payload;
6. the sender is allowed by *who* (a `member` MUST have announced itself in the call);
7. the room's switch of the type is on (§5) (the one exception is a `stage` with `m` = 0, which the room's switch cannot stop: stage.md §10);
8. the sender is within the rate of the type in this room.

Only then the screen event is given to the screen. A node that is not in the call a screen shows
does not see the event at all.

### 3.2 Rate and memory

The rate is counted per type, per room and per sender, **at the receiver**, from its own clock. A
modified sender that sends ten times the rate draws at most the rate on the receiver's screen. The
receiver MUST keep the count in bounded memory: it MUST NOT hold more than 4096 counters, and it
forgets a counter when its window has passed. When the bound is reached with every counter still
alive, the event that would need a new counter is dropped.

## 4. The sender

A node sends an event only if the same steps 3 to 8 would pass for itself, and it tells its screen
at once (the screen of the sender draws what the others draw). A refusal is an error of the call to
the node, with one of: the call is not known, the room has the type off, the sender is too fast, the
sender has no right. The screen MAY show a refusal in words; the words belong to the screen.

## 5. Room switches

A room may turn a type off. A **room switch** is a boolean named after the type (`throw`); a switch
that was never set is **on**.

- A switch is set by a moderator of the room (a member for whom the room's rights say *moderate*),
  with the `rcfg` kind: `{"v":1,"k":"rcfg","g":..,"r":..,"c":..,"s":{"throw":false}}`. The kind
  `tcfg` with `x` (`{"v":1,"k":"tcfg",...,"x":false}`) is the same as `s` = `{"throw":x}` and is
  read and written for the `throw` switch so that nodes of the first version work with it.
- A receiver MUST apply a setting only if the sender is a moderator of the room **now** and the call
  `c` is the call it knows. A setting from anyone else is dropped, so an ordinary member cannot
  turn a type off or on for the room.
- A switch with a name that is not in the registry is ignored; a message sets at most 16 names. The name
  **`whisper`** (vwhisper.md §10, MSG-VWHISPER-1) is such a switch: it turns whisper off for the room; whisper is a
  datagram and not an event of the registry of §3, so it has no row there. Its screen event `callwhisper`
  (`group`, `room`, `callId`, `from`, `phase` = `start` | `end`) is given by the target's own node only.
- The names **`door` and `knock` are reserved**: they are never a switch, and a reader drops them from
  `s` and from an `rcfg`. "Manage only" for switches does **not** override "the door does not change"
  (services.md §9.4.1 rule 4): nothing a moderator sends changes the door of a call that is going on.
- A setting is the room's, not the call's: a node keeps it while it knows the room, and forgets it
  when it forgets the calls.

### 5.1 Late entry and restart

A node that enters a room after a moderator set a switch, or restarts in it, does not hear the
`rcfg` that was sent before. Two announcements close the gap, both only from a moderator:

1. **On sight.** When a moderator's node sees an account announce itself in the call for the first
   time, and the room has a setting, it sends that account the current switches in an `rcfg`.
2. **In every `alive`.** A moderator's `alive` carries `s` with the current switches of the room
   whenever there is a setting. A receiver applies it like `rcfg` (§5), and gives its screen a
   `callcfg` only when a switch changed, so that a repeated announcement is not a stream of events.

A node that has not yet heard a setting treats every switch as on; the node of the moderator, which
knows the setting, drops an event of a switched-off type on its own side, and so does every node
that has heard it. The gap is therefore one `alive` (at most about 45 seconds) at most, and nobody
gains any access by it: a switch decides only whether a decoration is drawn.

## 6. Screen events

A node that accepts an event gives its screen one object (the group event of `SubscribeGroupEvents`).
`calldoor` has `group`, `room`, `callId`, `phase` (`knock`, `cancel`, `admitted`, `closed`) and, for
`knock` and `cancel`, `from` (the knocker's node ID); `closed` is what the knocker's screen gets when
nobody opened within 30 s. `callthrow` has the members `group`, `room`, `from` (the sender's node ID), `callId`, `throw`
and `target`. `callscrawl` adds `scrawl` (`color` by the receiver's own rule, `width`, `points` as `[t, x, y]`), `calldanmaku` adds
`danmaku` (`text`, `tone`). `callclip` has `clipStream` and `clipSeconds`; `callsnap` has `snapTiles` (the number of tiles the snapshot had). `calldice` (dice.md §14) has `dice`: `roll` (the id), `opener`, `sides` (2 is the coin), `phase`
(`open`, `commit`, `close`, `result`, `void`, `uncheckable`, `info`), `parts` (the participants' node IDs), and for `result`
`value` and `verified`, and `reroll` (how many void rolls in a row came before this one); "verified" is a property of
the node that shows it (dice.md §8). `callcfg` has `group`, `room`, `callId`, `throws` (the `throw` switch, kept for the
first version of the screen) and `switches` (every switch the message named). The screen has one bus
for them ([§9](#9-the-screen)); it never reads the wire.

## 7. Never in the log

A call event is taken by the call layer and never reaches the chat. The check is a test, not a
promise: after any registered event or door kind (§2.1) is sent and accepted, the conversation log of every member is
byte for byte what it was, and its history, feed and search show nothing new.

## 8. An older reader

- An older node ignores a kind it does not know (a type of this registry that it does not have),
  so it neither draws nor refuses it.
- An older node ignores `s`, `e` and the members it does not know; it has no switches and draws
  every throw that reaches it. It still obeys §3.1: it drops what it cannot read.
- A newer node never relies on an older one to enforce a limit: its own receiver does.

## 9. The screen

The screen has one **bus** of call events: the node's group events of the types of this registry
enter it, and the effects (a throw, and the later ones) subscribe to a type by name. An effect MUST
NOT read the node's events itself, MUST show a static version when the system asks for reduced
motion or the room asks for a still view, and MUST NOT flash more than three times a second. The
number of effects drawn at once is bounded, whatever the node accepted.
