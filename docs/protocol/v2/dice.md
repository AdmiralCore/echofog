# Fair dice and coin: a roll nobody can bend

Status: **application-layer format, version 1, DRAFT 2** (MSG-DICE-1, specification stage; draft 2
answers the first review). A roll is a coin or a die (d4, d6, d8, d10, d12, d20) that the people in a
call throw together, so that **no one, the thrower included, can choose or steer the result**, and
everybody who shows a result shows the same one, marked "verified". It is an ephemeral event of the
registry in [call-events.md](call-events.md): it is never written to the conversation log, never shown in
a history or a feed or found by a search, and a member who was not in the call never sees it.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted
as described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 0. Decisions

**D1. The channel is the call-event registry, not the log.** A roll is about a call that is going on: it
needs everybody present within seconds (§5), and its result is true for the moment. The log is for what
people write and keep. The receiver judges size, rate and memory under [call-events.md](call-events.md)
§3.1–§3.2, in bounded memory, outside the log. A roll **in a chat that is not a call is not part of this
version**: a commit-and-reveal needs the participants online together (§12).

**D2. Many hands, hashed together.** The result is a hash of the contributions of **all** participants,
each fixed by a commitment **before** anyone reveals. The thrower is a participant like any other. The
last one to reveal cannot choose a contribution (it is already fixed); what they can still do is
**withhold**, and withholding is visible, attributed, **costs the account its place in the dice of the
call**, and makes the roll **void** (§7). It cannot make a result of their choice.

**D3. Void, never a substitute.** A participant who does not reveal what they promised gets no default
contribution and the roll does not "continue without them": it **does not count** for anyone. A default
would let the last revealer pick between two outcomes; a void roll lets them only cancel, which costs
them (§7.2) and which everybody sees.

**D4. Every node verifies for itself.** There is no message "the result is 17". Each node computes the
result from what it received and shows "verified" only when every check of §8 holds on its own copy.
**"Verified" is a property of a node's own view, not of the roll**: a node that shows it shows the true
result of the roll as its own `close` defined it; a node that missed something shows "could not check"
or "void" for the same roll, and never a different number (§7.5).

**D5. The order of delivery does not matter.** What a node shows is a function of the **set** of events
it accepted, not of the order they arrived in (§5.1). Events that arrive early are kept for a short time
and applied when they can be.

**D6. A flag is local, and the cases where an honest account can get one are few and listed.** A node
flags an account only for what that node saw (§7.2); an honest account can be flagged only when it is
framed by an attacker's split `close` or hidden commit (§7.5, which costs the attacker one account too), or
when it drops out during a roll (§7.1), and the price is its place in the dice of that call at that node.
Anything that a node cannot tell from loss is told apart wherever it can (§7.4).

## 1. The event

Kind `dice`, in the call announcement of [call-events.md](call-events.md) §1, with the payload in `e`.
There are four phases, `e.ph`:

```json
{"v":1,"k":"dice","g":"<group>","r":"<room>","c":"<call id>","e":{"ph":"open","i":"<16 bytes hex>","n":6}}
{"v":1,"k":"dice","g":"..","r":"..","c":"..","e":{"ph":"commit","o":"<node id hex>","i":"<roll id hex>","h":"<32 bytes hex>"}}
{"v":1,"k":"dice","g":"..","r":"..","c":"..","e":{"ph":"close","i":"<roll id hex>","p":["<16 bytes hex>", "..."]}}
{"v":1,"k":"dice","g":"..","r":"..","c":"..","e":{"ph":"reveal","o":"<node id hex>","i":"<roll id hex>","s":"<32 bytes hex>","m":"<32 bytes hex or empty>"}}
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
| `m` | `reveal` | string | the manifest hash the revealer computed, 64 hex (§3.2), **or the empty string** when the revealer could not build the manifest (§7.4) |

A hex string MUST be lower-case and of exactly the length shown (`m` may also be empty); a member with
another type, length or case drops the event. A roll is named by the pair (opener, roll id), never by the
roll id alone, so two openers cannot collide on an id.

**Registry row** (to be added to [call-events.md](call-events.md) §3 with the implementation, with the
changes of §6.4):

| Kind | Payload | Size | Rate | Who | Switch | Screen event |
|---|---|---|---|---|---|---|
| `dice` | `e` as above | 1024 | 10 per 10 s per sender per room; `open` 1 per 10 s per sender per room (§6.2) | member | `dice` | `calldice` |

The largest message is `close` with 16 participants (16 × 34 bytes of `p`, plus the frame): under 800 bytes.

## 2. Who

A participant is **an account** (its node ID, authenticated by chat/2), not a device and not a name in
the JSON. One account is one contribution per roll, however many devices it has in the call.

A roll is open to the members of the call that have announced themselves ([call-events.md](call-events.md)
§3.1 item 6), have not switched `dice` off for the room (§6.1), have not been left out by the node's
policy (§7.2, §7.6) and are **not in the background-suspended state** (platforms.md §2: a node that is
suspended does not commit; it is never listed and never flagged). The opener takes part. **At most 16**
accounts take part in one roll; **at most 32** members MAY be in the call for a node to open one (the
number of messages of a roll grows with the square of the people, §6.3). Everybody else in the call is a
**bystander**: they see and verify the roll without contributing (§8). A person MAY choose "do not take
part" for themselves; their node then behaves as a bystander.

A roll needs **at least two participants**. A roll of one is a thrower choosing for themselves and is
never shown as a result.

## 3. The cryptography

All hashes are SHA-256. Strings below are the ASCII bytes of the label. `u8`, `u16`, `u32` are big-endian.
`‖` is concatenation. `str(x)` is `u16(length of x in bytes) ‖ x` for a UTF-8 string. `G`, `Rm`, `C` are the
group, room and call id of the event (`str` of the strings `g`, `r`, `c`; `r` may be empty). `O` is the
32-byte node ID of the opener, `I` the 16-byte roll id, `N` the number of sides as one byte, `id_k` the
32-byte node ID of participant *k*, `s_k` the participant's 32-byte secret.

### 3.1 The commitment

```
s_k = 32 bytes from the system's cryptographic random generator, fresh for every roll
h_k = SHA-256( "echofog/dice/commit/2" ‖ str(g) ‖ str(r) ‖ str(c) ‖ O ‖ I ‖ u8(N) ‖ id_k ‖ s_k )
```

`h_k` binds the secret to the group, room and call, the roll, its opener, its number of sides and the
participant, so a commitment or a reveal of one roll is no use in another roll, another room or another
call. A participant reusing a secret is possible only inside the roll it was committed to, and the roll
id is the opener's to choose: a node therefore **remembers the ids of every roll of the call that ended**
(at most 64 per room, the oldest forgotten first) and ignores an `open` of a pair (opener, id) it has
seen, not only for 30 s. `s_k` has 256 bits of entropy, so `h_k` hides it.

### 3.2 The manifest

When the commit phase is over (§5) the participants are fixed by `close`. A node that has a valid `commit`
from every participant of `close` builds the **manifest**: the participants sorted ascending by the 32-byte
node ID, each with its commitment:

```
M = SHA-256( "echofog/dice/manifest/2" ‖ str(g) ‖ str(r) ‖ str(c) ‖ O ‖ I ‖ u8(N) ‖ u8(count) ‖ (id_1 ‖ h_1) ‖ ... ‖ (id_count ‖ h_count) )
```

`M` is the node's own fingerprint of **who is in the roll and what each promised**. Two nodes that hold
different commitments of any participant, or whose `close` differ, hold different `M`.

### 3.3 The result

When a node holds a valid reveal from every participant (§5), with `s_k` in the same ascending order:

```
R = SHA-256( "echofog/dice/result/2" ‖ M ‖ s_1 ‖ ... ‖ s_count )
```

`R` is a 32-byte seed that no one decided: every `s_k` was fixed by `h_k` before any was shown, and `M`
fixes the set. The number rolled is:

```
uniform(R, N): for ctr = 0, 1, 2, ...:
    x = first 8 bytes of SHA-256( "echofog/dice/value/2" ‖ R ‖ u32(ctr) ), as a big-endian u64
    lim = (2^64 div N) * N
    if x < lim: return x mod N          (otherwise try the next ctr; the chance of a retry is below 2^-58)
value = 1 + uniform(R, N)               a die shows 1..N
```

A coin is `N = 2`: `1` is heads (орёл) and `2` is tails (решка). The loop removes the modulo bias; it is
deterministic, so every node that holds the same `R` shows the same value.

`expand(R, label, k)` for a later feature (§11) is `SHA-256("echofog/dice/expand/2" ‖ R ‖ u8(len(label)) ‖ label ‖ u32(k))`,
with the same rejection rule for any range. The vectors of §10 fix all of it.

## 4. The participants

`close` names the participants by the **first 16 bytes** of their node IDs. A node maps each prefix to the
account of the call whose ID starts with it and from which it holds a `commit` of this roll. If two accounts
of the call share a prefix, or a prefix names no account the node holds a `commit` from, the node cannot
build `M`: it reveals with an **empty `m`** (§7.4) and shows "could not check".

A prefix of 128 bits cannot be ground to collide with a **chosen** account (that would take about 2^128
work). Two accounts that **one attacker** creates can be made to collide in about 2^64 work, which gains
the attacker nothing: both are theirs, and an ambiguous prefix only turns the roll into "could not check".

The opener decides who is in `close` and sends **one** `close`. It cannot read any secret, so leaving
someone out or taking someone in is a choice made blind (§9, T4). A participant that sent a `commit` and
is not in `close` sees that, does not reveal, and is not counted.

## 5. The course of a roll

All windows are measured **by the receiver, on its own monotonic clock**, from the moment it accepted
the event named; nodes need no common time.

1. **open.** The opener sends `open` and, at once, its own `commit`. A node that accepts `open` (§6) and
   takes part answers with its `commit` **automatically**: participating costs a person nothing and is the
   default of a call that has dice on; a node that has `dice` off, is suspended, or whose person chose "do
   not take part" does not answer and is a bystander. The commit window is **6 s** from `open`.
2. **close.** The opener sends `close` after the commit window and at most **8 s** after `open`, naming
   those it holds a `commit` from. A node that gets no `close` within **10 s** of `open` forgets the roll
   (it **expired**, no blame).
3. **reveal.** A participant that finds itself in `close` sends `reveal` (its `s` and its `m`, or an empty
   `m`, §7.4) as soon as it has accepted `close`. The reveal window is **10 s** from the receiver's
   acceptance of `close` (it is long because a person's window may be minimised or a machine slow, §7.1).
4. **result.** When a node holds a valid `reveal` from every participant, it computes `R` and the value
   (§3.3) and checks §8. When the reveal window ends and a reveal is missing, the roll is **void** (§7);
   a reveal that arrives **up to 5 s after** the window is still not counted (the roll stays void) but is
   not a flag (§7.1).
5. **forget.** A node frees the state of the roll **30 s** after it ended; the **id** stays remembered for
   the whole call (§3.1).

### 5.1 Order of delivery

Events of one roll come from different senders by different paths, so any order is possible. A node
therefore keeps what it cannot use yet, in bounded memory, and applies it when it can:

- a `commit` that arrives before the `open` it answers: **at most 16 per room for at most 3 s**;
- a `reveal` that arrives before the node has accepted `close`, or before it holds the sender's `commit`:
  **at most one per account per roll, at most 16 per roll, until the end of the reveal window**; it is
  applied at once when `close` and the commit are both there;
- a `commit` from a participant of an accepted `close` that arrives after it: accepted (§6.1 item 3).

**An early `reveal` is harmless and is therefore kept, not dropped.** An honest participant reveals only
after it accepted `close`, when every commitment is already fixed. A `reveal` sent earlier shows only its
sender's own secret; a participant who commits afterwards could choose its secret in view of it, but the
result also contains the secret of every honest participant, which nobody knows before `close`, so no
choice made in view of an early secret can steer the result. The rule that **no commit is accepted from a
non-participant after `close`** (§6.1 item 3) keeps the set fixed.

What the node shows is then the same for every order of the same events; the implementation MUST have a
property test for this (§15 item 6).

## 6. What a receiver does

The receiver is the judge: the sender may be modified. Every limit is checked by the node that receives
the event, and an event that fails any step is **dropped without an answer** ([call-events.md](call-events.md) §3.1).

### 6.1 Checks, in order

The checks of [call-events.md](call-events.md) §3.1 items 1 to 8 apply, with the type `dice`. Then:

1. `ph` is one of the four and every member of the phase has the type and length of §1. A member the
   phase does not have is ignored; a member the phase needs and lacks drops the event.
2. `open`: `n` is allowed; the pair (opener, id) was not seen in this call; the room has fewer than 2 rolls
   under way and the opener has none under way (§6.2); the call has at most 32 members.
3. `commit`: the roll (`o`, `i`) is known, or the commit is kept (§5.1); the roll has no accepted `close`
   yet, **or** the sender is a participant of the accepted `close` and the node holds no commit of it yet
   (a commit that was only late in reaching this node); the sender is a member of the call; the sender has
   not already sent a `commit` of this roll (a second **different** one is equivocation, §7.3; an identical
   one is ignored). A commit from an account that is **not** in an accepted `close` is not accepted.
4. `close`: the sender is the opener of the roll; the roll has no `close` yet (a second **different** one is
   equivocation, §7.3); the opener's own prefix is in `p`; `p` has 2 to 16 entries, strictly ascending.
5. `reveal`: the sender is a participant of the accepted `close`, or the reveal is kept (§5.1), or it is a
   **stray** (§7.5); the sender has not already revealed; `SHA-256(commit label ‖ …)` equals the `commit`
   the node holds of the sender (otherwise §7.2: **mismatch**).
6. The sender is a member of the call, not blocked, not left out (§7.2), within the rate of §6.2, and a
   `member` that has announced itself.

### 6.2 Rate and memory

Counted by the receiver, from its own clock, in the bounded counters of [call-events.md](call-events.md) §3.2:

- `dice`: **10 events per 10 s per sender per room** (one roll takes one `commit` and one `reveal`, and
  for the opener `open` and `close`: a sender who opens one roll and takes part in another sends six; the
  limit leaves room for two of each, so honest events are never dropped by the rate).
- `open`: **1 per 10 s per sender per room**, in a counter of its own.
- **At most 2 rolls under way per room, and at most 1 per opener.** A roll under way is freed the moment it
  ends: with a result, void or expired; the slot is not held until the 30 s of §5.
- **At most 16 participants per roll**, one `commit` and one `reveal` each (32 bytes each): at most 1 KiB of
  state per roll, plus the kept events of §5.1 (at most 16 + 16 more). Ids of ended rolls: 64 per room (§3.1).
- **At most 64 left-out accounts per call** (§7.2); at the bound a new one evicts the oldest.

A sender that is modified and sends ten times the rate, or ten openers at once, draws at most the rolls
above on the receiver's screen and grows no memory beyond them.

### 6.3 The sender

A node sends only what the same checks would pass for itself, and tells its screen at once. A node MUST NOT
open a roll when the call has more than 32 members, when 2 rolls are under way or it has one, or when its
own `open` rate is spent; it tells the screen with one of: too many people, a roll is under way, too fast,
dice are off. The cost of a roll is about `(participants + 1) × 2 + 2` messages to each member of the call;
at 32 members this is on the order of a thousand small messages spread over 18 seconds, and the 32-member
limit is there to keep it so (§15 item 12 measures it).

### 6.4 What the implementation changes in the registry

The registry of [call-events.md](call-events.md) §3 has one rate per type and a decoder; `dice` needs more,
and the document MUST say so when the type is added (§3.2 and a new §3.3): a type MAY have **state** (the
rolls under way and ended, the kept events, the left-out accounts), **timers** (the windows of §5) and
**more than one counter** (`dice` and `open`), all in the same bounded memory as the counters of §3.2, and
the sentence "a later type adds no other branch to the node" is changed to name `dice` as the first type
with state. The moderator's switch `dice` ([call-events.md](call-events.md) §5), **when it changes, clears
every roll under way in the room** at every node that hears it, so a moderator can free the slots of a
room that someone is holding (§9, T7), and turn dice on again at once.

## 7. When something goes wrong

### 7.1 A participant does not reveal, or leaves

At the end of the reveal window the roll is **void**: no result, no "verified", on any node. Each node shows
who did not reveal. A participant that **leaves or drops** (announces `leave`, or its session to this node
ends) **after `close` and before its reveal is accepted** has not revealed, and this is **a flag too**: a
last revealer who has seen the others' secrets must not be able to cancel by dropping out and coming back.
The flag says "left during a roll", not "cheated", and costs the same (§7.2). A drop **before** `close`, or
**after** the participant's reveal was accepted, is nothing: nobody is waiting for it.

A reveal that arrives **after the window by less than 5 s** (a slow machine, a minimised window) is **not a
flag**: the roll stays void, the node shows "late", and the account is not left out. A reveal that does not
come at all is a flag.

### 7.2 A flag, and what it costs

A **flag** is local and in memory. It is raised for: a reveal that does not open its commitment
(**mismatch**: "revealed other than promised", at once, without waiting for the window), a reveal that did
not come (**no reveal**), a participant that left during a roll (§7.1), an equivocation the node saw (§7.3),
and a stray (§7.5).

**The first flag leaves the account out.** From that moment the node **ignores the dice events of that
account** and does not list it in a `close` it sends, until the call ends, **also when the account leaves
and enters again** (the node remembers the account, not the connection). The account is not told, which is
the rule of silence of [call-events.md](call-events.md) §3.1. A node shows a roll after a void as **"re-roll
No. k"** when the same opener opens again within 60 s of a void roll in the room, so everybody sees how many
times one throw was cancelled.

A flag never reaches the log, the profile or another call, and it does not travel: a node that did not see
the failure does not leave the account out. This is deliberate. Without signatures (§12) a node cannot prove
a failure to another, and a rule that spread accusations would let one liar silence an honest account at
every node.

### 7.3 Two messages that disagree

An account that sends two different `commit`s, or an opener that sends two different `close`s, for one
roll, has **equivocated**. A node that sees both voids the roll and flags the account. Equivocation that a
node does **not** see (a participant sends one `commit` to one node and another to a second) is caught by `M`
(§8 item 4) and by the reveal: the node whose copy of the commitment the reveal does not open sees a
mismatch and flags the account; the others see `m` that differ from their own and void without a flag.
Nobody sees a wrong result.

### 7.4 A node cannot check

A node that lacks a commitment, joined the call after the commit phase, or cannot map a prefix (§4) **still
reveals**: its secret is needed by the others to finish. It sends **an empty `m`** and shows "could not
check" for itself. A receiver takes an empty `m` as "this node could not verify", **not a flag and not a
break of the others' "verified"**: it checks the other things (§8) and does not count the empty `m` against
anyone. A hidden or lost `commit` can therefore no longer make an honest participant look like a
withholder, and cannot be used to leave an honest account out (§9, T12).

A node that **missed a reveal** shows "could not check": no result, no flag, until the window ends; if the
reveal never comes, §7.1 applies to the account that did not send it **to this node**.

### 7.5 Stray reveals and two views of one roll

An opener that sends **different `close`s to different members** (§9, T4a) makes two sets of nodes, each with
a consistent view and a different result. Each node's checks pass inside its own view, so each could show
"verified". What exposes it is a **stray**: a valid `reveal` from an account that is **not** in this node's
`close`, **whose commit the node holds from before it accepted its `close`**, and which names the same roll.
An honest participant that is not in a `close` does not reveal (§4), so a stray can come only from an account
that is in **another** `close` of the same roll, or from one that hid its commit from the opener. On a stray
the node **voids the roll** (reason "the roll has two views") and **flags both the opener and the sender of
the stray**: at least one of them is not behaving, and the node cannot tell which, so it takes a flag from
each. That is the price the attacker pays for either way of disturbing a roll (a split `close`, or a hidden
commit), the same price as withholding: one account left out. An honest account that was framed this way
loses its dice for the call at that node only.

A reveal from an account **whose commit the node does not hold** is not a stray (the node cannot check it) and
is ignored without a flag. What a node shows can differ from what another shows for the same roll only
between "verified" with a number, and "void" or "could not check" without one (D4): **never two numbers**,
unless the opener's `close`s differed **and** the participants of both views kept their reveals away from the
other view, which needs several participants to take part in the attack with the opener (§9, T4a).

### 7.6 Fresh members

A member that **joined the group less than 10 minutes ago** (by this node's copy of the group log) SHOULD
**not take part in a roll** (it is a bystander; the node does not list it, does not flag it). Accounts are
cheap in a group that is open by a link, and each cancelled roll costs the account (§7.2); this makes the
cheap supply slower. A group MAY change the time; it does not change the rule that the node, not the
sender, decides.

## 8. What "verified" means

A node shows a result **marked verified** only if **all** of the following hold on its own copy:

1. it accepted `open`, and `close`, within the windows of §5;
2. there are at least two participants and the opener is one of them;
3. for every participant it holds exactly one `commit` and exactly one `reveal`, and each `reveal` opens its
   `commit` (§6.1 item 5);
4. every `reveal` that carries an `m` carries one equal to the manifest `M` the node computed from its own
   commitments (an empty `m` is "could not check" and does not count against anyone, §7.4);
5. it saw no equivocation (§7.3), no stray (§7.5) and no flag on a participant of this roll;
6. the roll did not expire and no reveal came after the window.

The mark is the node's own statement about what it saw; it is **not** carried by any message, so no node
can forge it for another. The value and the mark are shown to the same people who see the call.

## 9. Threat analysis (summary)

The long form is in `reports/MSG-DICE-1-spec.md`. In short:

| # | Threat | What stops it |
|---|---|---|
| T1 | the thrower picks the result | the thrower commits before seeing anything, as any participant; `R` hashes all secrets (§3.3) |
| T2 | the last to reveal picks the result | every secret is fixed by its commitment; the last can only withhold, which voids the roll and leaves the account out (§7.1, §7.2) |
| T3 | a participant changes their secret | the reveal is checked against the commitment; a mismatch voids and flags at once (§7.2) |
| T4 | the opener chooses who takes part | blind: no secret is known at `close`; one `close` only |
| T4a | the opener sends different `close`s to two halves | exposed by a stray reveal: void on both views, opener and sender of the stray flagged (§7.5); remaining case in §9.1 |
| T5 | a commitment or reveal replayed | bound to the group, room, call, roll, opener, sides and account (§3.1); ids of ended rolls remembered for the call |
| T6 | different results on two screens | `M` in every reveal; stray rule; a result only when every check holds on that node (§8) |
| T7 | flooding, and holding the roll slots | the receiver's limits, bounded memory, one roll per opener, slots freed at the end, moderator clear (§6.2, §6.4) |
| T8 | an early secret so a late committer steers | harmless given one honest participant (§5.1); no commit accepted from a non-participant after `close` |
| T9 | modulo bias | rejection sampling (§3.3) |
| T10 | a forged "verified" | no message carries it; each node computes it (§8) |
| T11 | abort for selection (re-roll until it likes the result) | **residual**, with numbers, §9.1 |
| T12 | a hidden commit makes an honest participant look like a withholder | the node that lacks it reveals with an empty `m`; no flag (§7.4) |
| T13 | an honest participant flagged for being slow | reveal window 10 s; a late reveal is not a flag (§7.1) |

### 9.1 Residual: withholding for selection

A participant that is the last to reveal sees the result in advance and may withhold to cancel an outcome
it dislikes, then ask for another roll. It can always be the last (it waits). This is inherent in any
commit-and-reveal without a third party or a time lock. What this version does about it:

- **each cancel costs an account**: the first flag leaves the account out of the dice of the call at every
  node that saw it (§7.2), and a drop in the roll is the same as withholding (§7.1);
- the cancel is **seen**: the name, the reason, and "re-roll No. k" are on every screen;
- fresh members do not take part (§7.6), so an invitation link is not a supply of accounts in minutes.

**What an attacker with k accounts can still get.** Let *p* be the chance that one roll shows an outcome the
attacker likes. The attacker, as the last to reveal in each of k rolls, cancels while the outcome is bad and
spends one account per cancel, so **the chance that it gets a liked outcome within k accounts is
1 − (1 − p)^k**. For a coin and one side wanted (p = ½): 50 % with one account, 75 % with two, **87.5 % with
three**, 97 % with five. For a d20 and one face wanted (p = 1/20): 5 %, 9.8 %, 14 %, 23 %. The numbers grow with
the number of accounts the attacker has **in the group** (accounts are free; their time in the group is what
§7.6 charges), and each cancel is visible to the room. A game that stakes much on one roll MUST NOT rely on
it: it treats a void roll as the withholder's loss, never re-rolls silently (§11), and keeps the moderator's
clear and the room's switch `dice` for a room that is being worked on.

## 10. Vectors

The implementation adds `vectors/dice.json`, produced by the generator in `vectors/gen` (AD4): for fixed
node IDs, group, room, call, roll id and secrets, the commitments, the manifest, the seed `R`, and the values
of `uniform` for `N` in `{2, 4, 6, 8, 10, 12, 20}`, including **a manifest of 16 participants**, a case that
takes the retry of the rejection loop for **`N = 6` and for `N = 20`** (a seed with `x >= lim` at `ctr = 0`
for each), and a **negative** set: a reveal that does not open its commitment, a manifest with a different
commitment, a `close` with an unsorted list, a participant list of one, a commit of another group, room or
call. The tests of the node read the same file.

## 11. For later features

- **A shared public number.** `R` and `expand` give every node of the call the same unbiased random number
  with no one choosing it. A game that needs "a shuffled order", "who starts" or "a random pick" uses `expand`
  and `uniform`: a **public beacon**.
- **Not a secret deal.** `R` is **public**: every bystander computes it. It MUST NOT be used to deal secret
  roles or hidden cards (MSG-MAFIA-1). That needs a different construction and a different document, with
  (a) a **guarantee of the make-up** (three mafia of ten, not "each rolls a die") and (b) a **private reveal
  to each player**; and **signed** commitments and reveals (§12) will very likely be required, because without
  signatures neither a withholder nor a cheating dealer can be proved to the others.
- **Void is the withholder's loss.** A game MUST NOT quietly re-roll a void roll: it says who withheld.

## 12. Not in this version

- A roll in a chat that is not a call (an asynchronous commit-and-reveal with a longer clock and a record).
- **Signed events.** If every `commit`, `close` and `reveal` carried the sender's signature, a node could
  show another the two messages of an equivocation and a flag could travel as proof; §7.2 keeps flags local
  because nothing proves them. A later version adds the signature as an optional member (`sg`), and the place
  for it is reserved (a registry member that an older reader ignores, [call-events.md](call-events.md) §1).
  Not for the dice alone; for the game of MSG-MAFIA-1 it is probably necessary (§11).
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
the participants (node IDs) and, for `result`, `value`, `verified` and `reroll` (the number k of §7.2); for
`void`, the reason (`noreveal`, `left`, `late`, `mismatch`, `equivocation`, `twoviews`, `expired`) and the
accounts at fault. It carries no secret and no commitment: the screen never reads the wire.

- The result is drawn **once**, with a short animation of at most 1.5 s; **when the system asks for reduced
  motion, or the room or the user asks for a still view, the result appears at once** with the static faces of
  the dice. Nothing flashes more than three times a second.
- "Verified" is a visible mark with text, not colour alone. A void roll shows the reason and the name in
  words, in the neutral form, and "re-roll No. k" when it is one.
- The effects drawn at once are bounded (at most 2 rolls, §6.2). The sound of a throw is a separate switch.
- Text keys exist in `ru` and `en`, Russian in the neutral form: the roll, the coin sides, verified, void
  (no reveal, left, late, other than promised, two messages, two views, expired), could not check, left out of
  the dice, re-roll No. k, dice are off, too many people, a roll is under way, too fast, do not take part; a test
  lists them (the way `tones.test.mjs` does).
- A room whose moderator set the switch `dice` to off ([call-events.md](call-events.md) §5) shows no dice
  control and drops the events.

## 15. Tests the implementation MUST have

1. The vectors of §10, read by the node and the generator.
2. **Nobody steers:** with a fixed set of other secrets, changing the thrower's secret after the commitment
   makes the reveal a mismatch; a participant that commits last (a late `commit` after `close`) is not in the
   roll; the result for random secrets passes a chi-square test on `N = 6` and `N = 20` (fixed seeds).
3. **The last revealer:** with all but one revealed, withholding yields a void roll on every node, the account
   is left out at once at every node that saw it, and no value is shown anywhere; **a participant that drops
   (leave, or the session ends) after `close` and before its reveal is a flag**, and **coming back does not
   restore it**; a drop before `close` or after the reveal is nothing.
4. **Mismatch:** a reveal of other than promised voids at once and flags; the account is left out.
5. **Equivocation and views:** two different `commit`s; two different `close`s; a participant that sends
   different `commit`s to two nodes (no wrong result anywhere); **an opener that sends different `close`s to
   two halves of the call** (a stray reveal voids both views, flags the opener and the sender, **no two
   different "verified" numbers are shown**); **a participant that reveals only to part of the nodes** (some
   "verified" with the true value, some "could not check" or void, never a different number).
6. **Order of delivery** (property test): all permutations of the delivery of `open`, the `commit`s, `close`
   and the `reveal`s of a roll of four give the same state and the same result at a node; a `reveal` before
   `close`, a `reveal` before its `commit`, a `commit` before `open`: kept and applied, not lost, and an honest
   participant is **not** flagged for them.
7. **A commit hidden from one node:** the node reveals with an empty `m`; nobody is flagged; the others show
   "verified"; the node shows "could not check".
8. **The receiver is the judge:** a modified client that sends ten times the rate of `dice`, ten `open`s, a
   `close` with 17 participants, an unsorted `p`, an uppercase hex string, a Cf character in a name, an `open`
   with `n = 7`: at most the limits are drawn and no memory grows (counters, rolls, kept events, ids and
   left-out accounts are bounded). **Eight events** of one honest sender in two rolls at once are all counted
   (§6.2).
9. **Replay:** a `(opener, id)` again within 30 s and **after 30 s** of its end, in the same call, is
   ignored; a commit of another group, room or call does not open.
10. **Slots:** a roll frees its slot the moment it ends or expires; one opener cannot hold two; a moderator's
    `dice` off and on clears the rolls under way; two rolls under way refuse a third.
11. **A late reveal** (up to 5 s past the window) is not a flag; one that never comes is.
12. **Never in the log**, **an older reader**, **a roll of one** (never a result; a roll of two is one),
    **text keys** `ru` and `en`, and the **static view** under reduced motion and the `.still` switch, as in
    draft 1.
13. **Fresh members and suspended nodes:** a member that joined less than 10 minutes ago, and a node in the
    background-suspended state, are never listed and never flagged.
14. **Performance:** three modes, 4, 16 and 32 members in the call, with a 1080p60 stream running: the CPU of
    hashing and of the screen, the number of messages sent per roll, and the dropped frames of the stream; how
    it was measured, on what machine, in the report.
