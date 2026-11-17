# Live avatars: a set of poses that follows the voice

Status: **application-layer format, version 1** (MSG-AVA-1). This document defines the optional
**pose set** of a member of a group: up to six small pictures ("poses") that other members' screens
switch between while that member speaks (mouth closed, mouth open, ...). It is not a layer of the
wire protocol: a pose is a record of the group's conversation log, signed and synced like the group's
picture (the `profile` record of the same conversation log), and adds no proto field, frame or number.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted
as described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

**What is sent and what is not.** Only the *pictures* of the member's own set are sent, once, when the
member sets them. **Nothing that comes from sound is sent**: not a level, not "speaking", not the pose
that is shown. Each viewer picks the pose locally, from the voice level of that member that the viewer's
call already decodes, with the same detector that draws the speaking ring (§6). A member's microphone
is not captured for this feature and not read twice.

## 1. Where a pose lives

A pose is one event of the group's conversation log, kind **12** (`avatar`), written by the member
about **themselves** (the author is the member; there is no field for another member):

```
body = version (1 byte, MUST be 1) | slot (1 byte, 0..5) | image (0..43008 bytes)
```

- The body is not a protobuf message: it is these bytes, so that no `.proto` and no generated code
  change. `version` other than 1, a `slot` above 5, or a body shorter than two bytes is refused.
- `image` empty takes the pose away (the slot is empty). A set is **the poses an author's slots
  hold now**; slots need not be contiguous, but a set is *live* only when slot `0` and at least one other
  slot are present (§5). Slot `0` alone is a still picture. A set without slot `0` is no set: the
  ordinary avatar is shown.
- The event is a normal signed event (author, lamport, seq, timestamp). The newest event of one
  `(author, slot)` wins, by the same order as the group's picture: Lamport clock, then author, then
  sequence number. An older event of the same slot is kept in the log and has no effect.

## 2. Limits (the receiver is the judge)

| Limit | Value |
|---|---|
| poses in a set | at most **6** (slots 0..5) |
| one image | at most **43008** bytes (42 KiB) |
| a whole set | at most **262144** bytes (256 KiB); six full poses are 252 KiB, so this is a second guard, not a lower one |
| image format | **PNG** or **WebP** (the magic bytes decide, not the name); no JPEG, GIF, SVG. **No animation**: a WebP with the animation flag of `VP8X` and a PNG with an `acTL` chunk (APNG) are refused, because a picture that animates by itself could flash faster than §7 allows |
| picture size | at most **512 x 512** pixels, read from the header (PNG `IHDR`; WebP `VP8 `, `VP8L` or `VP8X`); a header that cannot be read is refused. This bounds what a viewer decodes: 42 KiB of PNG can claim 30000 x 30000 |
| events of one author about poses in one group's log | at most **64** (the newest of each slot is the set; older ones are kept as history and count) |
| who | a member of the group (the right to write is not needed: a member who may not post may still have a face) |

- One event is at most `MaxEventSize` (64 KiB) like every event: that is the first guard against a
  10 MB picture or a set of 50 poses, and it holds in the log layer before the pose reaches a node's
  state. The checks above are made by every receiver **again**, whatever the sender's app did.
- A receiver MUST drop, without an answer and without storing the image, an event that fails any
  line above. Dropping one event does not drop the author's other poses.
- Memory: a receiver keeps, per member of a group, at most the six images and a counter. A forged
  stream of valid events cannot grow it past the 64 events of the quota (the 65th is refused).
- The poses are part of the log: they travel with sync like any record, and a new member of the group
  gets them with the history. They are not written to the **feed**: the event is not a message, is not
  shown in the conversation, not found by search, and has no notification.

## 3. Old clients

A build that does not know kind 12 reads it as an event of an unknown kind: it keeps and forwards it
(subject to its limit for unknown kinds), shows nothing, and shows the member's **ordinary avatar**
(the contact picture, or the coloured initials). It MUST NOT show an error, an empty avatar or a
broken image. Nothing else is required of it. A build that knows kind 12 and has the feature turned
off (§7) behaves the same way.

## 4. What the viewer shows

- **Static** (a list, a chat, a profile): a reader MAY show slot `0` where an ordinary avatar goes and
  the viewer has no picture of their own for that member (a contact picture the viewer set wins). The
  first version draws the set **only in the call**; lists and chats keep the ordinary avatar.
- **In a call**: the tile of a member (voice room, group call; the viewer's own tile too) shows the live
  set (§5) while it has no camera on it. A stream of a member with a set MAY show their avatar in a
  corner of the stream tile (the "PNGtuber" mode, §8); the stream itself is not changed.
- A member without a set, with a set that is not live, or with the feature off shows the ordinary
  avatar. The ring that says "speaking" stays as it was.

## 5. Choosing a pose

The viewer has, for the member, the poses of slots `s_0 < s_1 < ... < s_k` that are present and valid
(`k >= 1` for a live set; otherwise §4 last bullet).

1. Not speaking (the call's detector says the member is silent): the pose of slot `0`.
2. Speaking, with the voice level `L` in `(0, 1]` that the call reports for the speaking ring (the
   measured level scaled so that 1 is a full voice, in steps of 5 %): the speaking poses are
   `s_1 ... s_k`; the band is `min(k - 1, floor(L * k))`; the pose is `s_(band + 1)`. With two poses
   the speaking pose is always slot `1`; with four, three speaking bands share `(0, 1]`.
3. A pose is held at least **350 ms** before the next change (the same hold as the speaking ring,
   `RING_HOLD` 340 ms, rounded up), so the picture never changes more than **three times a second**,
   whatever the voice does. The first change after a still period is immediate.
4. The change of one picture to the next is a cut or a fade of at most 120 ms and never a bounce or a
   zoom. With reduced motion (§7) it is a cut.

The level and the detector are the ones of the call (the speaking threshold and the level of the speaking
ring). The set does not add a threshold, a second detector, or a second read of the audio.

## 6. Sound stays on the device

No frame, event, field or announcement is sent because of the voice level. The tests of this
feature check that a sender that is speaking calls nothing on the network side for it: the call
announcements (`fogcall2:` events, [call-events.md](call-events.md)) are the same with the feature on
and off, and the set is not sent again when the voice changes.

## 7. Switches and motion

- **The viewer's switch** "Live avatars" (default **on**) turns the feature off for the viewer: every
  member shows the ordinary avatar (§3 behaviour). It is a setting of the device, not of the room; it
  is not sent.
- **The member's own switch** (the set is used) is the existence of the set: taking the poses away
  (empty images, or "remove") ends it for everybody.
- **Reduced motion** (the system's `prefers-reduced-motion`, or the app's own `.still`): poses change as
  cuts, with no fade, no scale, no movement; the hold of §5 item 3 still applies.
- Nothing of this feature flashes more than three times a second, in any state.

## 8. "PNGtuber" over a stream

A viewer MAY turn on, per device, "avatar over a stream": the stream tile of a member that has a live
set shows the set in a corner, driven by §5 from the member's voice that the viewer already has. The
stream and its audio are not changed, nothing is sent, and the corner follows the switches of §7.

## 9. Interface text

The texts are keys in `ru` and `en`; the Russian text addresses the person in the neutral form (no
past-tense verbs about them). Keys: `avatarLive.title`, `avatarLive.hint`, `avatarLive.slot.0` ..
`avatarLive.slot.5`, `avatarLive.add`, `avatarLive.remove`, `avatarLive.switch`,
`avatarLive.overStream`, `avatarLive.tooBig`, `avatarLive.bad`, `avatarLive.full`, `avatarLive.saved`.

## 10. What the tests check

Red first, in the log layer (`convlog`) and the node: a forged set of 10 MB or of 50 poses is dropped
and does not grow memory; an image of the wrong format, with a header that claims more than 512 x 512,
or with a bad slot is dropped; the 65th event is refused; the newest event of a slot wins whatever the
order; a removal empties the slot; an author cannot set the poses of another; the event is not a
message (the feed and the search are unchanged); a build that does not know the kind keeps it. In the
screen: the pose follows the detector, changes no more than three times a second, is a cut under reduced
motion, the switch turns it off, nothing is sent for the voice, and every key exists in `ru` and `en`.
