# Combos: when five reactions go off at once

Status: **application-layer behaviour, version 1** (MSG-COMBO-1). This document defines when a
message's reactions "burst" over the chat. It is not a wire-protocol layer and it adds nothing to a
message: the count is read from the reactions the conversation log already holds
([conversation-log.md](../../../echofog-core-oss/docs/design/conversation-log.md) §2.5), on each
device, without a server. No proto field, field number or `metadata` member changes, and no server
stores or inspects a combo.

A combo is a **hint for the view**, like a tone ([tones.md](tones.md)) or a drawing
([doodles.md](doodles.md)). Reactions stay the truth: an older client, a client that does not know
combos and a log reader show the ordinary reactions with their counts and names.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be
interpreted as described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. Where a combo is counted

A reaction is a signed event in the conversation log: a person, an emoji, set or cleared. The log
keeps one register per (message, emoji, person) — the last writer wins — so a message carries, for
each emoji, the people who currently hold it ([conversation-log.md](../../../echofog-core-oss/docs/design/conversation-log.md) §2.5).
Each register also carries the author's clock value of the reaction, in milliseconds, as it was
written into the signed event.

The app exposes that state as the message's reactions: for each emoji, the people (`by`) and the
time of each of those reactions (`at`), in the same order. Both values are the same on every
device, because both come from the signed events and not from the reading device's clock.

`at` is a **view field**: it is derived from the log and is not sent anywhere. A core that predates
this document may omit it; a reader that finds no `at` shows the reactions as ordinary reactions
and never bursts them.

## 2. The rule

**N = 5 people, window = 60 000 ms.**

For one message:

1. Take the reactions that are currently on. A reaction that was cleared is not there; a person who
   cleared and set it again is there once, with the time of the set that stands.
2. For each emoji, sort its people by the reaction time, then by the person's id, both ascending.
3. The emoji bursts when some **five consecutive people in that order** have a last time minus a
   first time of at most 60 000 ms. Five people who never fit into one 60-second window do not
   burst.
4. Only distinct people count. The log holds one register per person; a second press by the same
   person replaces the first and adds nobody to the count. A person cannot make a combo alone.
5. A message bursts **at most once per emoji**: the key (rule 6) holds the emoji, so the same emoji
   never bursts twice on one message, while another emoji on that message may burst later, once.
   When more than one emoji qualifies at the same moment, the one whose fifth reaction is earliest
   wins; equal times are decided by the emoji's code points, ascending.
6. The burst key is the message id (lowercase hex) and the winning emoji, joined by `/`. It depends
   only on the log, so every device computes the same key.
7. A deleted message, a system line, a call invitation and imported history without reaction times
   do not burst.

The result is a set of bursts: read the same log twice, in any order and on any device, and the set
is the same. The count never uses the local wall clock, a random number or the order in which the
events happened to arrive.

**Clock skew.** Reaction times are the authors' clocks. A badly set clock can move a burst in time,
and two people whose clocks differ by minutes can make a burst that looks early or late; it cannot
make two clients disagree about the set. There is no server to correct the clocks, and this
document does not add one.

## 3. Shown once

A client keeps a local set of the burst keys it has already shown, in its own settings storage, and
shows a key only once. A re-read, a scroll, a restart or a redraw never repeats it. A burst that the
loaded history already carries when a chat is opened does not play at all: only a burst that forms
in front of the reader plays, and then once. The set is bounded (500 keys; the oldest is forgotten
first).

The key is local bookkeeping, never an event: it is not signed, not sent, and two devices may show
the same burst once each, because each of them sees it for the first time. The conversation is not
changed by what a device has already shown.

## 4. An older client

An older client reads the reactions exactly as before: emoji, count and who set them. It never sees
a new field, an error or an empty bubble, and it does not burst anything. Nothing in `metadata` is
needed for a combo; the field stays exactly as [tones.md](tones.md) and [doodles.md](doodles.md)
define it.

A newer client that reads a log written by an older core has no reaction times and shows no bursts
for it; the reactions themselves are shown normally.

## 5. Limits and frequency

| Limit | Value | When exceeded |
|---|---|---|
| people in one combo | 5 distinct people | fewer: no burst |
| window | 60 000 ms | five people outside one window: no burst |
| bursts per message and emoji | 1 | the same emoji is never shown twice; another emoji that qualifies at the same moment is not shown |
| reaction changes by one person | at least 400 ms apart | the sender refuses locally, writes no event and shows a clear line |
| reaction changes by one person | at most 15 per minute | the same |
| shown burst keys kept | 500 | the oldest key is forgotten; a device that forgot may show that burst once again |

The frequency limit is the sender's own: a client MUST NOT write reaction events faster than the
table allows. It does not change the wire and it is not a moderation tool; a reader accepts the
reactions that are in the signed log. The point of the limit is that one person's spam cannot make
the chat flicker with bursts: a combo still needs five different people.

## 6. Motion

The burst is drawn over the chat: the winning emoji, large, rising and fading, with its count. It is
decoration only:

- When the system asks for reduced motion (`prefers-reduced-motion: reduce`) or the person turned on
  the client's own **reduce motion** switch (the one of MSG-FUN-1), the client MUST NOT animate it.
  The static variant — the emoji and the count, still — is shown for the same short time. There is
  no separate combo switch.
- The burst MUST NOT change the layout, the height of a message, the scroll position or the
  selection. It is painted above the feed with `pointer-events: none`, takes no focus and blocks no
  press.
- The burst makes no sound.

## 7. Why this is not on the wire

The rule is a pure function of the conversation log. Every participant already holds the same
reactions and the same signed times, so every participant reaches the same burst without asking
anyone. A server would add a place to store the answer, a way to disagree with the log and a target
for spam, and would still have to explain a client that was offline when the fifth reaction
arrived. The log already explains it.

## 8. Example

Five people react to one message with 🔥 at 0 s, 8 s, 20 s, 41 s and 59 s. The five fit into one
60-second window: the message bursts with 🔥. A sixth person reacts at 61 s: the burst is unchanged,
because 🔥 has already burst on this message. A seventh presses 🔥 again at 62 s instead of the
sixth: the same person's register is replaced, so there are still five people and one burst.

Four people react within a minute and the fifth at 61 s: no burst. Two different emoji are set by
five people in the same minute: only the one whose fifth reaction came first bursts; if its
reactions are cleared and five people set the other one, that emoji bursts then, once. Opening the
chat again, on the same device, shows the reactions and no second burst.

## 9. Not in this version

- A configurable N or window, or a per-community rule: the numbers are fixed here.
- Combos for a call, a sticker, a drawing stroke or a pin: only reactions on a message.
- A sound, a badge or a notification for a burst: it is seen in the open chat.
- Storage or synchronisation of the shown keys between devices: each device remembers its own.
- Correcting clock skew or agreeing on a network time: no server is involved.
- Any server-side storage, search or filtering of reactions or combos: the journal is local and the
  message travels peer to peer.
