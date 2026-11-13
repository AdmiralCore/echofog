# Achievements: what the log already proves

Status: **application-layer behaviour, version 1** (MSG-ACH-1). This document defines the personal
and shared achievements a client computes for itself. It is not a wire-protocol layer: no field,
event kind, `metadata` member or server is added, and nothing is sent to anyone. The count is read
from the signed events the conversation log already holds
([conversation-log.md](../../../echofog-core-oss/docs/design/conversation-log.md) §2.2, §2.5), on
each device.

An achievement is a **souvenir of the local log**, like a combo ([combos.md](combos.md)) or a
drawing ([doodles.md](doodles.md)). An older client simply shows no achievements; the log is not
changed by this document.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be
interpreted as described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. Where an achievement is counted

Achievements are a pure function of the conversation log of one account:

- only events the log **accepted** are read. Every event carries its author's Ed25519 signature
  over the signed bytes, and `Ingest` verifies it before a view exists
  ([conversation-log.md](../../../echofog-core-oss/docs/design/conversation-log.md) §2.2). A
  message from a stranger, a forged author, a bad signature or a tampered body leaves no view and
  therefore counts for nothing;
- the log's resolved views are read, so a deleted message does not count as a message, an edit
  replaces the text and a cleared reaction is not held. Legacy history imported from v1 is **not**
  counted: it was not signed by its authors;
- the count never uses the reading device's wall clock, a random number or the arrival order. It
  uses the authors' signed `ts_ms` values (display-time, but covered by the signature) and the
  Lamport-ordered log;
- there is no server, no network call, no upload and no shared storage. Two devices with the same
  log compute the same set.

## 2. The set

`personal` achievements are about my own signed events. `shared` achievements are about a
conversation as a whole: every participant computes the same answer from the same log, and the
achievement names no person and no conversation.

| ID | Kind | Goal | Counted from | Rule |
|---|---|---|---|---|
| `messages-1000` | personal | 1000 | my `MSG` events of kind text or file | one message counts once; deleted, system lines, call invitations and legacy history do not |
| `midnight-50` | personal | 50 | the same messages | the signed `ts_ms` falls in 00:00–03:59:59.999 **UTC** |
| `combo-master` | personal | 1 | `REACT` events | a message bursts by the rule of [combos.md](combos.md) §2 (5 distinct people, one emoji, 60 s) and I am one of the five |
| `year-together` | shared | 365 days | the signed `ts_ms` of text and file messages in one conversation | the newest message is at least 365 × 24 h after the oldest; my own participation is not required |
| `first-call` | shared | 1 | `MSG` events whose text starts with `fogcall://` | the first call invitation in a conversation; deleted invitations do not count |
| `circle-10` | shared | 10 | the authors of text and file messages in one conversation | ten distinct authors wrote there and I am one of them |

The IDs are stable keys, never shown as text on a card. The order in the table is the display
order: personal first, then shared.

**Why not "100 hours in voice" and "first stream".** This version has no signed event that says a
call or a stream happened for how long: call invitations are signed messages, but the call itself,
its duration and the screen share are not in the log. A count of voice hours would have to come
from the device's unsigned call state, which this document does not treat as evidence. These two
achievements wait for a signed call/stream event in a later version; inventing them from the local
clock would be a lie. `first-call` is the honest part that the log does prove.

## 3. Why this cannot be forged by someone else

- An event names its author by the public key and is signed by that key; a relay, a sync peer or a
  group member cannot change the author, the time, the text or the reaction without breaking the
  signature. A forged event is refused on ingest and never becomes a view.
- A direct conversation accepts events only from its two participants; a group accepts an event
  only from somebody in its membership history at that point. An event from a total stranger is
  dropped ([conversation-log.md](../../../echofog-core-oss/docs/design/conversation-log.md) §7).
- There is no channel for "someone told me this achievement is true": the client does not read
  achievement data from the network at all. A peer cannot inject a count, and no server can raise
  one.
- A person can always lie **about themselves** on their own device (a patched client, a changed
  local clock, a hand-edited database). That is self-deception and is out of scope: a card is a
  souvenir, not a certificate. What the rules prevent is making **another person's** events, or a
  shared count, from unsigned or foreign data.

**Clock.** The signed `ts_ms` is the author's clock. A badly set clock can move `midnight-50`,
`year-together` and `first-call` in time; it cannot make two devices disagree about the set, and it
cannot add events. No server corrects clocks, and this document adds none. `midnight-50` uses UTC
so that the machine's time zone does not change the answer. Because `year-together` is shared, a
participant who lies about their own clock can move it (and a stranger cannot: their event is not
in the log). It is a souvenir of the conversation, not proof of elapsed time to a third party.

## 4. Recompute, do not accumulate

The answer is a fresh function of the current log: reading it twice, after a restart, or after
dropping the cached list gives the same items in the same order with the same progress. There is no
incremental counter to double, no "shown" flag inside the count, and no event that records an
achievement. The only local bookkeeping is the set of already-played opening animations (like the
combo keys of [combos.md](combos.md) §3); it changes nothing about what is unlocked.

Progress is capped at the goal. `at`, when present, is the signed time at which the rule became
true (the fifth reaction, the tenth author, the day the year closed, the invitation), and 0 for a
goal that is only a count.

## 5. The switch

Settings carry **"do not show my achievements"** (`hideAchievements`, local, off by default). When
it is on:

- personal achievements are not counted and are not returned at all — the client does not compute
  them and the screen does not show them;
- shared achievements stay: they describe a conversation, not a person, and a participant who
  hid their own souvenirs does not erase what the space lived through.

The switch is stored next to the profile's UI settings and survives a restart. It is not a network
setting and is not sent anywhere.

## 6. What a card may contain

"Save as a picture" draws a social-media card from an unlocked achievement. The card MUST contain
only:

- the achievement's title, its one-line rule and its progress;
- a fixed drawing and the product name.

It MUST NOT contain keys, addresses, peer IDs, conversation IDs, group names, contact names, file
names, message text or any other identifier. The card is drawn on the device from the fields above;
no other field of the achievement or of the log is passed to the drawing code. The PNG's own file
name is fixed (`echofog-achievement.png`) and carries no user data.

## 7. The opening

Opening the achievements screen plays a full-screen confirmation with confetti. It is decoration:

- When the system asks for reduced motion (`prefers-reduced-motion: reduce`) or the person turned on
  the client's own **reduce motion** switch, the screen MUST NOT animate and MUST show the static
  variant: the badge, the title and the progress, no falling pieces.
- The confetti is painted above the screen with `pointer-events: none`, takes no focus, blocks no
  press and makes no sound.
- An achievement that was already unlocked when the log was read does not replay: only the opening
  of the screen plays the animation, once per opening.

## 8. Limits

| Limit | Value | When exceeded |
|---|---|---|
| personal messages counted | all | a very large log makes the first count slower; the result is the same |
| achievement definitions | 6 | a version adds one by a new ID; unknown IDs from a newer client are ignored by this one |
| card fields | title, rule, progress, drawing, product name | anything else is not drawn |

A newer client may add achievements. An older client does not know their IDs and simply shows the
ones it knows; nothing in the log or on the wire marks an achievement, so no migration is needed.

## 9. Not in this version

- A server, an account-wide profile, a leaderboard, a rating of "who is worse" or any comparison
  between people. Achievements are not ranked.
- Counting other people's unsigned or imported events, or accepting a count from a peer.
- Voice hours, stream time and other facts the log does not sign.
- Community-defined achievements with custom rules (MSG-ACH-2), badges next to a name, or
  notifications that push an achievement to a chat.
- Sound, a notification or a message in the log when an achievement unlocks.
