# Sound reactions: a reaction that plays a short sound

Status: **application-layer format, version 1** (MSG-SOUNDREACT-1). A group (a space) keeps a small set of short
sounds, each tied to one reaction emoji. When somebody reacts to a message with that emoji, a client that has the
setting on plays the sound. The reaction itself is the ordinary reaction of [services.md](services.md) §4.3
(`convlog` kind `REACT`): **nothing about it changes**, so an older client shows the emoji and plays nothing.

The key words MUST, MUST NOT, SHOULD, MAY are used as in RFC 2119 and RFC 8174.

## 1. Where the set lives (the decision)

Scouting (the places that already hold a community's small objects): the group's picture (`PROFILE`, last writer
wins, 48 KiB, `Manage` right), the pixel wall (own kind, own rules), a file attachment (travels apart from the log
and has no list), and the reaction itself (a key of at most 64 bytes, no room for audio).

Chosen: **a new `convlog` kind `SOUND` (12)**, modelled on `PROFILE`:

- it is an event of the group's log, so it syncs, is signed, and every member that holds the same events holds the
  same set;
- only a member with the **`Manage`** right may set or remove a sound (the receiver checks it, as for `PROFILE`);
- an event is at most `MaxEventSize` (64 KiB), so a sound is held to **48 KiB** (stricter than the 100 KiB of the
  task; two seconds of Opus is a few KiB);
- it is not a message: it never enters the feed, search, unread counters or the reactions of a message;
- only groups have a set. A direct chat has none (a `SOUND` event there is refused).

The slot of a sound is the **reaction emoji** it is bound to: the key of §3.

An older build keeps an event of an unknown kind and shows nothing (the rule for unknown kinds already in the log
code), so a group with sounds stays valid for it.

## 2. The body

```
message SoundBody {
  string emoji = 1;   // the slot: a valid reaction key (1..64 bytes of UTF-8)
  bytes  audio = 2;   // an Ogg Opus file; empty: take the sound of this slot away
}
```

A set is **last writer wins per slot** (by the Lamport clock, then the author, then the sequence number, as the
group's picture). The whole set is a function of the events held.

## 3. What a receiver checks (it is the judge)

The receiver of a `SOUND` event MUST refuse it (the event is not applied; the log stays as it was) when:

1. the conversation is not a group, or the author does not hold `Manage`;
2. `emoji` is not a valid reaction key;
3. `audio` is longer than **48 KiB**;
4. `audio` is not an **Ogg Opus** stream: it must begin with `OggS`, its first packet must be `OpusHead` (version 1,
   1 or 2 channels), and every page must have a correct header;
5. its **duration is more than 2000 ms**. The duration is read from the headers: the granule position of the last
   page minus the pre-skip of `OpusHead`, at 48 000 samples a second. A file with no granule position (no last
   page) is refused;
6. the group already holds **24** sounds and this one takes a new slot. A slot that is taken away frees its place.
   (A log also keeps at most 48 slots, taken away or not, and refuses more.)

An empty `audio` takes the slot's sound away and needs only 1 and 2.

The player (§5) checks again, because the bytes are untrusted wherever they came from: it decodes the file, and a
file that does not decode, or decodes to more than 2 s, is **not played** and the reaction is shown as an ordinary
one.

## 4. The reaction

A reaction is not changed: the key is the emoji, as before. There is no new field in the event, in `metadata`, or in
the view of a message, and **no event is added** by the sound: the log after a sound reaction holds exactly the
reaction event and nothing more.

## 5. Playing

A client plays the sound of a slot when a **new** reaction with that emoji arrives in a chat of the group
(a reaction that was already in the history at load does not play; neither does one that is cleared). Rules, all
kept **by the receiver**; the sender cannot change them:

| Rule | Value |
|---|---|
| per person | at most **1** sound in **2 s** from one reacting person; more is silent |
| at once | at most **3** sounds playing together; a fourth is silent |
| length | at most 2 s (the file's own length; checked as in §3) |
| switches | the general sound switch and the separate **«sounds of reactions»** switch (default: on) are both honoured |
| background | when the window is hidden or not focused, nothing plays |
| do not disturb | a muted chat (the existing mute of a chat) plays nothing; there is no other global mode yet |
| reduced motion | the sound is a separate matter: it plays when its switch is on; motion has no part in it |

Silent never means hidden: the reaction is always shown.

Own reactions play for their author under the same rules, so the sound can be heard before it is sent to others.

## 6. Limits of this format

- A sound is not a message: it cannot be sent to one person, it belongs to the group.
- A member who is not allowed `Manage` cannot add sounds; a moderator can take one away by setting an empty slot.
- The set is as honest as the members with `Manage`: a manager can put a loud sound in. The width of the format
  (2 s, 48 KiB, three at once, one per two seconds, a switch) is what keeps this from being a weapon.

## 7. Tests

`internal/services/convlog` (the checks of §3, the Ogg reader, last writer wins, the limit of 24, no change of
messages or of the log beyond the reaction), `frontend/test/soundreact.test.mjs` (the rules of §5, the switches, the
texts in both languages).
