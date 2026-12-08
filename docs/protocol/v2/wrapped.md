# Community wrapped: a month or a year of a group, counted on the device

Status: **application-layer behaviour, version 1** (MSG-WRAPPED-1). This document defines the recap a client
computes for itself about one group: who wrote most, the message that got the most reactions, the night owl,
the biggest combo and the time spent in voice. It is not a layer of the wire protocol: no field, event kind,
`metadata` member or server is added, nothing is sent to anyone and nothing is written to the log. It reuses
the counting rules of [achievements.md](achievements.md) (§1 of that document applies here word for word) and
the burst rule of [combos.md](combos.md) §2. An older client simply shows no recap.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted as
described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. What is counted

The recap is a pure function of **the conversation log of one group** and of one **period**: a calendar month
(`YYYY-MM`) or a calendar year (`YYYY`), both in **UTC**, so that the time zone of the machine does not change
the answer. A message is in the period when its signed `ts_ms` is; the reading device's clock never enters.

Only messages of kind `text` or `file` that are not deleted, not legacy and not system lines are *messages*
(achievements.md §1). Only events the log accepted are read: a forged author or a bad signature leaves no view
and counts for nothing.

| Item | Rule | Value | Tie |
|---|---|---|---|
| `chatty` | the author with the most messages in the period | that author's number of messages | the lowest author ID (hex) |
| `meme` | the message with the most reactions in the period (all emoji together; reactions by their signed time) | the number of reactions, and the emoji with the most of them on that message | the earlier message, then the lower message ID; the lower emoji |
| `night` | the author with the most messages whose signed time falls in 00:00–03:59:59.999 UTC | that author's number | the lowest author ID |
| `combo` | the largest burst: most distinct people with one emoji on one message inside 60 s ([combos.md](combos.md) §2); at least 5, else absent | the number of people | the earlier burst |
| `voice` | **this device's own time in this group's calls** in the period | whole minutes | — |

Two devices with the same log compute the same `chatty`, `meme`, `night` and `combo`. **`voice` is not in the
log** (achievements.md §2: no signed event says a call lasted a given time). It is the device's own, unsigned
record of the calls it took part in, shown only to its owner, labelled "on this device" and never combined
with anything another device says. A device that was not in a call has no voice time for it.

## 2. Nobody is named

The log can say who won, but this document gives no way to carry **somebody else's wish to stay out**: nothing
is sent, so a person who would rather not appear cannot tell the other devices. The only design that keeps
every person's choice without a network is therefore that **no person is named anywhere in the recap**: not on
a card, not on the screen. The recap says "the most talkative member wrote 1 240 messages" and, on the
winner's own device only, "that is you".

- `mine` is true for an item only when this account is the winner of it (or took part in the biggest burst)
  and the switch of §3 is off.
- A card and the screen carry numbers and one fixed sentence per item, never an ID, a key, an address, a name,
  a group name or a message text.

## 3. The switch: hide me

Settings carry **"do not show me in recaps"** (`hideWrapped`, local, off by default). When it is on, on this
device:

- this account's own events are **left out** of every item (it cannot win, and its burst does not count),
  `mine` is false everywhere and `voice` is not returned;
- the others' items remain.

The recap of this device then differs from the recap another device computes for the same log: that is the
price of a switch that sends nothing, and it is stated on the screen ("totals may differ from other members'").
The switch is not a network setting and is not stored anywhere but the settings file of the profile.

## 4. The card

"Save as a picture" draws a vertical picture, **1080 × 1920 (9:16)**, from these fields and no others:

| Field | Content |
|---|---|
| `item` | one of `chatty`, `meme`, `night`, `combo`, `voice`, `total` (a fixed title is drawn for it) |
| `period` | the month or year, written by the client from the period key |
| `value` | one whole number |
| `emoji` | for `meme` only: one emoji of the reactions (at most 16 bytes of UTF-8, one grapheme); otherwise empty |
| `mine` | true: the fixed line "this is you" is drawn |

The drawing code gets nothing else. The file name is fixed (`echofog-wrapped.png`). Colours and layout follow the
theme; with reduced motion or "Animations: off" the screen shows the cards still, and the opening animation of
the screen never plays (the same rule as achievements.md §7).

## 5. Limits and compatibility

| Limit | Value |
|---|---|
| periods | a month or a year, UTC; the client offers the last 24 months and 3 years |
| messages read | all the group has in the period (the answer is the same, the first read may be slower) |
| `emoji` | one grapheme, at most 16 bytes |
| `value` | 0 .. 2³¹−1 |

Nothing in the log or on the wire marks a recap, so there is no migration. A newer client may add an item by a
new key; this client ignores a key it does not know.

## 6. Not in this version

- A name, an avatar, a leaderboard or any ranking of people; a comparison between groups.
- A network: no upload, no share link made by the app (a saved picture is a file the person sends by hand), no
  server and no message in the log when a recap is looked at.
- Voice time of other people, stream time, and other facts the log does not sign.
