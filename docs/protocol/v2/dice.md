# Fair dice and coin: a roll nobody can bend

Status: **application-layer format, version 1, DRAFT** (MSG-DICE-1, specification stage). A roll is
a coin or a die (d4, d6, d8, d10, d12, d20) that the people in a call throw together, so that **no
one, the thrower included, can choose or steer the result**, and everybody sees the same result
marked "verified". It is an ephemeral event of the registry in [call-events.md](call-events.md): it is
never written to the conversation log, never shown in a history or a feed or found by a search, and a
member who was not in the call never sees it.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted
as described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 0. Decisions

**D1. The channel is the call-event registry, not the log.** A roll is about a call that is going on:
it needs everybody to be present within seconds (§5), and its result is true for the moment. The log
is for what people write and keep; a roll that nobody can join later has no business in it. This also
gives the limits for free: the receiver judges size, rate and memory under
[call-events.md](call-events.md) §3.1–§3.2, in bounded memory, outside the log.
A roll **in a chat that is not a call is not part of this version**: a commit-and-reveal needs the
participants online together, and a chat does not. A later version may add a longer, asynchronous form
with its own record (§12).

**D2. Many hands, hashed together.** The result is a hash of the contributions of **all** participants,
each fixed by a commitment **before** anyone reveals. The thrower is a participant like any other: they
commit before they have seen anything, so they cannot choose either. The last one to reveal cannot
choose a contribution (it is already fixed); the only thing they can still do is **withhold**, and
withholding is visible, attributed, and makes the roll **void** (§7). It cannot make a result of their
choice.

**D3. Void, never a substitute.** A participant who does not reveal what they promised does not get a
default contribution and the roll does not "continue without them": the roll **does not count** for
anyone. A default would let the last revealer pick between two outcomes (reveal, or withhold); a void
roll lets them only cancel, which everybody sees and which marks them (§7.2).

**D4. Every node verifies for itself.** There is no message "the result is 17". Each node computes the
result from the commitments and reveals it received, and shows "verified" only when every check of §8
holds on its own copy. Nobody, the thrower included, announces a result that others must believe.

## 1. The event

Kind `dice`, in the call announcement of [call-events.md](call-events.md) §1, with the payload in `e`.
There are four phases, `e.ph`:

```json
{"v":1,"k":"dice","g":"<group>","r":"<room>","c":"<call id>","e":{"ph":"open","i":"<16 bytes hex>","n":6}}
{"v":1,"k":"dice","g":"..","r":"..","c":"..","e":{"ph":"commit","o":"<node id hex>","i":"<roll id hex>","h":"<32 bytes hex>"}}
{"v":1,"k":"dice","g":"..","r":"..","c":"..","e":{"ph":"close","i":"<roll id hex>","p":["<16 bytes hex>", "..."]}}
{"v":1,"k":"dice","g":"..","r":"..","c":"..","e":{"ph":"reveal","o":"<node id hex>","i":"<roll id hex>","s":"<32 bytes hex>","m":"<32 bytes hex>"}}
```

| Member of `e` | Phases | Type | Meaning |
|---|---|---|---|
| `ph` | all | string | `open`, `commit`, `close` or `reveal`; anything else drops the event |
| `i` | all | string | the **roll id**, 16 random bytes, 32 lower-case hex characters, chosen by the opener |
| `n` | `open` | integer | the number of sides: one of `2` (a coin), `4`, `6`, `8`, `10`, `12`, `20`; anything else drops the event |
| `o` | `commit`, `reveal` | string | the **opener**: the node ID (32 bytes, 64 hex) of whoever sent `open` |
| `h` | `commit` | string | the commitment, 32 bytes, 64 hex (§3.1) |
| `p` | `close` | array | the participants, §4: 2 to 16 distinct strings of 32 hex characters (the first 16 bytes of a node ID), strictly ascending; the opener MUST be one of them |
| `s` | `reveal` | string | the secret, 32 bytes, 64 hex |
| `m` | `reveal` | string | the manifest hash the revealer computed, 32 bytes, 64 hex (§3.2) |

A hex string MUST be lower-case and of exactly the length shown; a member with another type, length or
case drops the event. A roll is named by the pair (opener, roll id), never by the roll id alone, so two
openers cannot collide on an id.

**Registry row** (to be added to [call-events.md](call-events.md) §3 with the implementation):

| Kind | Payload | Size | Rate | Who | Switch | Screen event |
|---|---|---|---|---|---|---|
| `dice` | `e` as above | 1024 | 6 per 10 s per sender per room; `open` 1 per 10 s per sender per room (§6.2) | member | `dice` | `calldice` |

The largest message is `close` with 16 participants (16 × 34 bytes of `p`, plus the frame): under 800 bytes.

## 2. Who

A participant is **an account** (its node ID, authenticated by chat/2), not a device and not a name in
the JSON. One account is one contribution per roll, however many devices it has in the call.

A roll is open to the members of the call that have announced themselves ([call-events.md](call-events.md)
§3.1 item 6) and have not switched `dice` off for the room (§6.1). The opener takes part. **At most 16**
accounts take part in one roll; **at most 32** members MAY be in the call for a node to open one (the
number of messages of a roll grows with the square of the people, §6.3). Everybody else in the call is a
**bystander**: they see and verify the roll without contributing (§8).

A roll needs **at least two participants**. A roll of one is a thrower choosing for themselves and is
never shown as a result.

## 3. The cryptography

All hashes are SHA-256. Every input has a fixed length or is a fixed-length field; strings below are the
ASCII bytes of the label. `u8`, `u32` are big-endian. `‖` is concatenation. `O` is the 32-byte node ID of
the opener, `I` the 16-byte roll id, `N` the number of sides as one byte, `id_k` the 32-byte node ID of
participant *k*, `s_k` the participant's 32-byte secret.

### 3.1 The commitment

```
s_k = 32 bytes from the system's cryptographic random generator, fresh for every roll
h_k = SHA-256( "echofog/dice/commit/1" ‖ O ‖ I ‖ u8(N) ‖ id_k ‖ s_k )
```

`h_k` binds the secret to the roll, its opener, its number of sides and the participant, so a commitment
or a reveal of one roll is no use in another, and a participant cannot reuse a secret across rolls. `s_k`
has 256 bits of entropy, so `h_k` hides it.

### 3.2 The manifest

When the commit phase is over (§5) the participants are fixed by `close`. A node that has a valid
`commit` from every participant of `close` builds the **manifest**: the participants sorted ascending by
the 32-byte node ID, each with its commitment:

```
M = SHA-256( "echofog/dice/manifest/1" ‖ O ‖ I ‖ u8(N) ‖ u8(count) ‖ (id_1 ‖ h_1) ‖ ... ‖ (id_count ‖ h_count) )
```

`M` is the node's own fingerprint of **who is in the roll and what each promised**. Two nodes that hold
different commitments of any participant (because that participant sent two different ones, §7.3) hold
different `M`.

### 3.3 The result

When a node holds a valid reveal from every participant (§5), with `s_k` in the same ascending order:

```
R = SHA-256( "echofog/dice/result/1" ‖ M ‖ s_1 ‖ ... ‖ s_count )
```

`R` is a 32-byte seed that no one decided: every `s_k` was fixed by `h_k` before any was shown, and `M`
fixes the set. The number rolled is:

```
uniform(R, N): for ctr = 0, 1, 2, ...:
    x = first 8 bytes of SHA-256( "echofog/dice/value/1" ‖ R ‖ u32(ctr) ), as a big-endian u64
    lim = (2^64 div N) * N
    if x < lim: return x mod N          (otherwise try the next ctr; the chance of a retry is below 2^-58)
value = 1 + uniform(R, N)               a die shows 1..N
```

A coin is `N = 2`: `1` is heads (орёл) and `2` is tails (решка). The loop removes the modulo bias; it is
deterministic, so every node that holds the same `R` shows the same value.

`expand(R, label, k)` for a later feature (§11) is `SHA-256("echofog/dice/expand/1" ‖ R ‖ u8(len(label)) ‖ label ‖ u32(k))`,
with the same rejection rule for any range. The vectors of §10 fix all of it.

## 4. The participants

`close` names the participants by the **first 16 bytes** of their node IDs. A node maps each prefix to
the account of the call whose ID starts with it and from which it holds a `commit` of this roll; if two
accounts of the call share a prefix, or a prefix names no account the node holds a `commit` from, the
node cannot build `M` and the roll is **unverifiable** for it (§7.4): it does not reveal and shows
"could not check". A 128-bit prefix cannot be ground to collide, so this is only a loss, never a trick.

The opener decides who is in `close` and sends **one** `close`. It cannot read any secret, so leaving
someone out or taking someone in is a choice made blind (§9, T4). A participant that sent a `commit` and
is not in `close` sees that, does not reveal, and is not counted.

## 5. The course of a roll

All windows are measured **by the receiver, on its own monotonic clock**, from the moment it accepted
the event named; nodes need no common time.

1. **open.** The opener sends `open` and, at once, its own `commit`. A node that accepts `open` (§6)
   and takes part answers with its `commit` **automatically**: participating costs a person nothing
   and is the default of a call that has dice on; a node that has `dice` off, or a person who muted
   dice, does not answer and is a bystander. The commit window is **6 s** from `open`.
2. **close.** The opener sends `close` after the commit window and at most **8 s** after `open`, naming
   those it holds a `commit` from. A node that gets no `close` within **10 s** of `open` forgets the roll
   (it **expired**, no blame).
3. **reveal.** A participant that finds itself in `close` and has a commit from everybody listed sends
   `reveal` (its `s` and its `M`). A `reveal` sent before the sender has accepted `close` is not
   accepted (§6.1 item 7). The reveal window is **6 s** from the receiver's acceptance of `close`.
4. **result.** When a node holds a valid `reveal` from every participant, it computes `R` and the value
   (§3.3) and checks §8. When the reveal window ends and a reveal is missing, the roll is **void** (§7).
5. **forget.** A node forgets everything about the roll **30 s** after it ended; until then a repeated
   `open` of the same (opener, id) is ignored.

A `commit` may reach a node before the `open` it answers, because the two come from different senders.
A node keeps such `commit`s, **at most 16 per room for at most 3 s**, and applies them when the `open`
arrives; after 3 s it drops them.

## 6. What a receiver does

The receiver is the judge: the sender may be modified. Every limit is checked by the node that
receives the event, and an event that fails any step is **dropped without an answer**
([call-events.md](call-events.md) §3.1).

### 6.1 Checks, in order

The checks of [call-events.md](call-events.md) §3.1 items 1 to 8 apply, with the type `dice`. Then:

1. `ph` is one of the four and every member of the phase has the type and length of §1. A member the
   phase does not have is ignored; a member the phase needs and lacks drops the event.
2. `open`: `n` is allowed; no roll of this room has the same (opener, id); the room has fewer than 2 rolls
   under way (§6.2); the call has at most 32 members.
3. `commit`: the roll (`o`, `i`) is known, or the commit is kept (§5); the roll has no accepted `close` yet,
   **or** the sender is one of the participants of the accepted `close` and the node holds no commit of it yet
   (a commit that was only late in reaching this node; it cannot steer, because a commit that differs from what
   the others hold makes the manifests differ, §7.3); the sender is a member of the call; the sender has not
   already sent a `commit` of this roll (a second **different** one is equivocation, §7.3; an identical one is
   ignored).
4. `close`: the sender is the opener of the roll; the roll has no `close` yet (a second **different** one is
   equivocation, §7.3); the opener's own prefix is in `p`; `p` has 2 to 16 entries, strictly ascending; the
   node holds a `commit` of every entry, or will not reveal (§4).
5. `reveal`: the roll has an accepted `close`; the sender is one of its participants and has not already
   revealed; `SHA-256(commit label ‖ O ‖ I ‖ N ‖ id ‖ s)` equals the `commit` the node holds of the sender
   (otherwise §7.2: **mismatch**).
6. The sender is a member of the call, not blocked, within the rate of §6.2, and a `member` that has
   announced itself.
7. A `reveal` that arrives before the node has accepted `close` of that roll is **dropped**, not kept: an
   early secret would let a late committer steer (§9, T8).

### 6.2 Rate and memory

Counted by the receiver, from its own clock, in the bounded counters of [call-events.md](call-events.md) §3.2:

- `dice`: **6 events per 10 s per sender per room** (a roll takes one `commit`, one `reveal` and, for the
  opener, `open` and `close`: four events).
- `open`: **1 per 10 s per sender per room**, in a counter of its own.
- **At most 2 rolls under way per room**; an `open` beyond that is dropped.
- **At most 16 participants per roll**, one `commit` and one `reveal` each (32 bytes each): at most 1 KiB
  of state per roll. Ended rolls are kept 30 s (§5), at most 8 per room.
- **At most 64 flagged accounts per call** (§7.2); at the bound a new flag evicts the oldest.

A sender that is modified and sends ten times the rate, or ten openers at once, draws at most the rolls
above on the receiver's screen and grows no memory beyond them.

### 6.3 The sender

A node sends only what the same checks would pass for itself, and tells its screen at once. A node
MUST NOT open a roll when the call has more than 32 members, when 2 rolls are under way, or when its own
`open` rate is spent; it tells the screen with one of: too many people, a roll is under way, too fast,
dice are off. The cost of a roll is about `(participants + 1) × 2 + 2` messages to each member of the call;
at 32 members this is on the order of a thousand small messages spread over 16 seconds, and the 32-member
limit is there to keep it so.

## 7. When something goes wrong

### 7.1 A participant does not reveal

At the end of the reveal window the roll is **void**: no result, no "verified", on any node. Each node
shows who did not reveal. The reason is told apart, by what the node knows:

- the participant **left** the call (announced `leave`, or its session to this node ended) during the
  roll: "left". It is not a mark: a connection can break;
- otherwise: "did not reveal" and it is a **flag** (§7.2).

### 7.2 A participant reveals something else

A `reveal` whose `s` does not open the participant's `commit` is **mismatch**: the strongest flag, "revealed
other than promised". The roll is void; the revealer is flagged at once, without waiting for the window.

A **flag** is local and in memory: the node marks the account in the call for the rest of the call, shows
the mark on the roll that caused it and next to the account's name in the dice panel, and counts. After
**3 flags** of one account in a call the node **ignores that account's `dice` events** until the call ends
(the account is not told, which is the rule of silence of [call-events.md](call-events.md) §3.1). A flag
never reaches the log, the profile or another call.

### 7.3 Two messages that disagree

An account that sends two different `commit`s, or an opener that sends two different `close`s, for one
roll, has **equivocated**. A node that sees both voids the roll and flags the account as in §7.2. Equivocation
that a node does **not** see (a participant sends one `commit` to one node and another to a second) is
caught by `M` (§8 item 4): the two nodes compute different manifests, the reveals' `m` differ from the
node's own, and the roll is void for them; nobody sees a wrong result. Whom to blame is not known to those
nodes, so they flag nobody.

### 7.4 A node cannot check

A node that lacks a commitment, joined the call after the commit phase, cannot map a prefix, or missed a
reveal shows "could not check": no result, no flag. A bystander that saw everything shows the same result
as the participants. A participant that could not build `M` does not reveal (§4); the others cannot tell that
from withholding and show "did not reveal" for it. This is rare (a commit is lost between two nodes of a
reliable transport) and costs at worst a flag; it is a known unfairness, not a way to steer.

## 8. What "verified" means

A node shows a result **marked verified** only if **all** of the following hold on its own copy:

1. it accepted `open`, and `close`, within the windows of §5;
2. there are at least two participants and the opener is one of them;
3. for every participant it holds exactly one `commit` and exactly one `reveal`, and each `reveal` opens its
   `commit` (§6.1 item 5);
4. every `reveal` carries an `m` equal to the manifest `M` the node computed from its own commitments;
5. it saw no equivocation (§7.3) and no flag on a participant of this roll;
6. the roll did not expire and no reveal came after the window.

The mark is the node's own statement about what it saw; it is **not** carried by any message, so no node
can forge it for another. The value and the mark are shown to the same people who see the call.

## 9. Threat analysis (summary)

The long form is in `reports/MSG-DICE-1-spec.md`. In short:

| # | Threat | What stops it |
|---|---|---|
| T1 | the thrower picks the result | the thrower commits before seeing anything, as any participant; `R` hashes all secrets (§3.3) |
| T2 | the last to reveal picks the result | every secret is fixed by its commitment; the last can only withhold, which voids the roll and flags them (§7.1, D3) |
| T3 | a participant changes their secret | the reveal is checked against the commitment; a mismatch voids and flags (§7.2) |
| T4 | the opener chooses who takes part | blind: no secret is known at `close`; one `close` only; equivocation is caught (§7.3) |
| T5 | a commitment or reveal replayed | bound to the roll, opener, sides and account (§3.1) |
| T6 | different results on two screens | `M` in every reveal; a result only when all agree (§8 item 4) |
| T7 | flooding | the receiver's limits and bounded memory (§6.2) |
| T8 | a secret shown early so a late committer steers | commits close before any reveal is accepted; an early reveal is dropped (§6.1 item 7) |
| T9 | modulo bias | rejection sampling (§3.3) |
| T10 | a forged "verified" | no message carries it; each node computes it (§8) |
| T11 | abort for selection (re-roll until it likes the result) | **residual**, §9.1 |

### 9.1 Residual: withholding for selection

A participant that is the last to reveal sees the result in advance and may withhold to cancel an outcome
it dislikes, then ask for another roll. This is inherent in any commit-and-reveal without a third party or
a time lock. It is bounded here: the cancelled roll shows a name and a mark to everybody; three marks silence
the account for the call; the opener rate limits repeats (1 per 10 s). It is **not** bounded by the protocol
beyond that, and a game that stakes much on one roll MUST treat a void roll as the withholder's loss, not
re-roll silently (§11).

## 10. Vectors

The implementation adds `vectors/dice.json`, produced by the generator in `vectors/gen` (AD4): for fixed
node IDs, roll id and secrets, the commitments, the manifest, the seed `R`, and the values of `uniform` for
`N` in `{2, 4, 6, 8, 10, 12, 20}`, including a case that takes the retry of the rejection loop (a seed
chosen so that `x >= lim` for `N = 6` at `ctr = 0`), and a **negative** set: a reveal that does not open its
commitment, a manifest with a different commitment, a `close` with an unsorted list, a participant list of
one. The tests of the node read the same file.

## 11. For later features

- **A shared public number.** `R` and `expand` give every node of the call the same unbiased random number
  with no one choosing it. A game that needs "a shuffled order" or "a random pick" uses `expand` and
  `uniform`.
- **Not a secret deal.** `R` is **public**: every bystander computes it. It MUST NOT be used to deal secret
  roles or hidden cards (MSG-MAFIA-1): a role dealt from `R` is known to everybody who watched. Secret deals
  need a different construction (one commitment and one private reveal per player) and a different document.
- **Void is the withholder's loss.** A game MUST NOT quietly re-roll a void roll: it says who withheld.

## 12. Not in this version

- A roll in a chat that is not a call (an asynchronous commit-and-reveal with a longer clock and a record).
- A third-party receipt that proves a roll later: it needs each commitment and reveal **signed** by the
  participant's device key and kept somewhere; chat/2 authenticates a message only to its receiver.
- A roll with more than 16 participants, or with more than 32 members in the call.
- Dice other than the seven of §1, and several dice in one roll.

## 13. An older reader

An older node ignores the kind `dice` ([call-events.md](call-events.md) §8): it neither draws nor refuses it,
it does not answer the `open`, and it is a bystander that sees nothing. The opener's `close` lists only
accounts it received a `commit` from, so an older node is never listed and never blamed. A newer node never
relies on an older one to enforce a limit.

## 14. The screen

The node gives its screen **one** event, `calldice`, of the group events, with `group`, `room`, `callId`,
`roll` (the roll id), `opener`, `sides`, `phase` (`open`, `commit`, `close`, `result`, `void`, `uncheckable`),
the participants (node IDs) and, for `result`, `value` and `verified`; for `void`, the reason (`noreveal`,
`mismatch`, `left`, `equivocation`, `expired`) and the accounts at fault. It carries no secret and no
commitment: the screen never reads the wire.

- The result is drawn **once**, with a short animation of at most 1.5 s; **when the system asks for reduced
  motion, or the room or the user asks for a still view, the result appears at once** with the static
  faces of the dice. Nothing flashes more than three times a second.
- "Verified" is a visible mark with text, not colour alone. A void roll shows the reason and the name in
  words, in the neutral form.
- The effects drawn at once are bounded (at most 2 rolls, §6.2). The sound of a throw is a separate switch.
- Text keys exist in `ru` and `en`, Russian in the neutral form: the roll, the coin sides, verified, void
  (no reveal, other than promised, left, two messages, expired), could not check, flagged, dice are off,
  too many people, a roll is under way, too fast; a test lists them (the way `tones.test.mjs` does).
- A room whose moderator set the switch `dice` to off ([call-events.md](call-events.md) §5) shows no
  dice control and drops the events.

## 15. Tests the implementation MUST have

1. The vectors of §10, read by the node and the generator.
2. **Nobody steers:** with a fixed set of other secrets, changing the thrower's secret after the commitment
   makes the reveal a mismatch; a participant that commits last (a late `commit` after `close`) is not in the
   roll; the result for random secrets passes a chi-square test on `N = 6` and `N = 20` (the test is a bound,
   not a flake: fixed seeds).
3. **The last revealer:** with all but one revealed, withholding yields a void roll on every node and the
   flag; no value is shown on any node.
4. **Mismatch:** a reveal of other than promised voids the roll at once and flags the sender; three flags
   silence the account and a fourth roll of it is not shown.
5. **Equivocation:** two different `commit`s, two different `close`s, and a participant that sends different
   `commit`s to two nodes (the nodes' `M` differ, no wrong result is shown anywhere).
6. **Early reveal** is dropped; a **late commit** is dropped; a `reveal` of a roll with no `close` is dropped.
7. **The receiver is the judge:** a modified client that sends ten times the rate of `dice`, ten `open`s, a
   `close` with 17 participants, an unsorted `p`, an uppercase hex string, a Cf character in a name, an
   `open` with `n = 7`: at most the limits are drawn and no memory grows (counters, rolls and flags are
   bounded).
8. **Never in the log:** after a whole roll, the conversation log of every member is byte for byte what it
   was ([call-events.md](call-events.md) §7).
9. **An older reader** ignores every phase and is never listed.
10. **A roll of one** is never shown as a result; a roll of two is.
11. **Text keys** `ru` and `en`, and the static view under reduced motion and the `.still` switch.
12. **Performance:** a call of four with a 1080p60 stream: the cost of a roll in CPU and dropped frames
    (how it was measured, on what machine, in the report).
