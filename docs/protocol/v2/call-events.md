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

- The whole `metadata` MUST NOT exceed 1024 bytes, and a type MAY set a smaller limit (§3). A
  longer message is dropped before it is parsed.
- chat/2 has already sealed and authenticated the message: the sender is an authenticated account
  (its node ID), never a name inside the JSON.
- A member the reader does not know is ignored. A kind the reader does not know is ignored whole.
  Neither is an error and neither is shown.

## 2. Lifecycle kinds

`call`, `alive`, `end` and `leave` start, keep, close and leave a call. They are not ephemeral
events and are not part of the registry; they are listed here because the registry depends on them:

- `alive` is repeated by every member in the call about every 45 seconds, and a call nobody
  announced for 150 seconds is over. The set of members *in the call* is the set of accounts that
  announced it, `call` and `alive` included, and did not `leave`.
- `call` and `alive` MAY carry `s` (§5).

## 3. The registry

Every ephemeral event type is one entry of the registry. An implementation MUST NOT handle an
event outside it, and a type has nothing but the following, all set in one place:

| Field | Meaning |
|---|---|
| kind | the value of `k` on the wire |
| decoder | reads and checks the payload; a payload it refuses is dropped |
| size | the largest `metadata` this type accepts, at most 1024 bytes |
| rate | how many events one sender may send in one room in a window: `burst` per `window` |
| who | who may send it: `member` (anyone in the call), `host` (who started the call, or a moderator of the room), `moderator` (a moderator of the room) |
| switch | the room switch that turns the type off (§5), or none |
| never in the log | MUST be set: the type is never written to the conversation log (§7) |
| screen event | the event the node gives its screen when it accepts one |

Registered types:

| Kind | Payload | Size | Rate | Who | Switch | Screen event |
|---|---|---|---|---|---|---|
| `throw` | `t` one of `tomato`, `heart`, `confetti`, `slipper`; `p` a 32-byte peer ID in hex | 1024 | 1 per 3 s | member | `throw` | `callthrow` |
| `scrawl` | `e`: `w` 1..3, `p` at most 24 points ([call-scrawls.md](call-scrawls.md)) | 512 | 5 per 1 s | member | `scrawl` | `callscrawl` |
| `danmaku` | `e`: `text` 1..60 characters, `tone` ([call-danmaku.md](call-danmaku.md)) | 512 | 1 per 2 s | member | `danmaku` | `calldanmaku` |

A later type adds a row here, a decoder, and its tests; it adds no other branch to the node.

### 3.1 What a receiver does with an event

The receiver is the judge: the sender may be modified, so every limit is checked by the node that
receives the event, and an event that fails any step is **dropped without an answer** (a refusal
tells a modified client what to adjust). In order:

1. the message is a `fogcall2:` message, no longer than the type's size, and a JSON object with
   `v` = 1;
2. `k` is in the registry; otherwise it is ignored;
3. the sender is an authenticated account that is a member of the group, is not blocked, and has
   the right to call (and to speak in the room) in it;
4. the room named by `r` exists and is a voice room, and the call `c` is the call this node knows
   in it;
5. the decoder accepts the payload;
6. the sender is allowed by *who* (a `member` MUST have announced itself in the call);
7. the room's switch of the type is on (§5);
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
- A switch with a name that is not in the registry is ignored; a message sets at most 16 names.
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
`callthrow` has the members `group`, `room`, `from` (the sender's node ID), `callId`, `throw`
and `target`. `callscrawl` adds `scrawl` (`color` by the receiver's own rule, `width`, `points` as `[t, x, y]`), `calldanmaku` adds
`danmaku` (`text`, `tone`). `callcfg` has `group`, `room`, `callId`, `throws` (the `throw` switch, kept for the
first version of the screen) and `switches` (every switch the message named). The screen has one bus
for them ([§9](#9-the-screen)); it never reads the wire.

## 7. Never in the log

A call event is taken by the call layer and never reaches the chat. The check is a test, not a
promise: after any registered event is sent and accepted, the conversation log of every member is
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
