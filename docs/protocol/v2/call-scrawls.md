# Scrawls: drawing over a stream

Status: **application-layer format, version 1** (MSG-FUN-4). A scrawl is a line that anybody in a
call draws over the picture of a stream; it fades after three seconds. It is an ephemeral event of
the registry in [call-events.md](call-events.md): it is never written to the conversation log, never
shown in a history, and a member who was not in the call never sees it. The stroke encoding is the
one of [doodles.md](doodles.md) §4; the grid, the colour and the limits are this document's.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be
interpreted as described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. The event

Kind `scrawl`, in the call announcement of [call-events.md](call-events.md) §1, with the payload in `e`:

```json
{"v":1,"k":"scrawl","g":"<group>","r":"<room>","c":"<call id>","e":{"w":2,"p":"<points>"}}
```

| Member of `e` | Type | Meaning |
|---|---|---|
| `w` | integer | the width class: `1` thin, `2` normal, `3` thick; anything else drops the event |
| `p` | string | the points of one **segment**, §3 |

A stroke longer than one segment is sent as consecutive segments; a segment starts where the last one
ended. The segment is the unit that is sent, judged and drawn: the receiver has no state of a "stroke
in progress", so a lost segment is a gap in a line and nothing else.

There is no colour member. The colour is **the sender's, decided by the receiver** (§4).

## 2. Coordinates belong to the picture, not to the window

A viewer's window has any size and the stream has black bars (letterbox) when their shapes differ.
Coordinates are therefore fractions of **the video frame**, never of the window or of the player:

```
x, y  integers 0 .. 4095;   x = 0 is the left edge of the frame, x = 4095 its right edge
                            y = 0 is the top edge of the frame,  y = 4095 its bottom edge
```

A client MUST map a pointer to the frame the picture occupies inside its player (the player's box
without the black bars), and MUST NOT take a point outside that frame: a pointer on a black bar draws
nothing. It MUST draw the received point at the same fraction of its own frame, whatever shape its
window and its frame have. The aspect ratio of the stream is the stream's own, not 4:3.

## 3. Points

The points of a segment are encoded as in [doodles.md](doodles.md) §4: four values per point (`t`, `x`,
`y`, `pressure`), the first absolute and the others as deltas, zig-zag, unsigned LEB128, base64url without
padding. The differences from a drawing:

- `t` is milliseconds from the start of the segment, `0 .. 2000`, non-decreasing;
- `x`, `y` are in `0 .. 4095` (§2);
- `pressure` MUST be `128` and is otherwise ignored: a scrawl has no pressure.

A segment has at most **24 points**, and at least one. A decoder MUST reject a point outside the ranges,
a time that goes back, a varint longer than 10 bytes, a truncated or non-canonical string, and more points
than the limit; a rejected segment is dropped whole, never cut to fit.

## 4. Colour

Every person has one colour in a call, and it is the same on every screen. The receiver takes it from the
sender's node ID: the index into the community palette of [doodles.md](doodles.md) §2 is
`2 + (FNV-1a-32 of the 32 bytes of the node ID) mod 10`, that is `2 .. 11` (never ink or paper, so a line is
seen on a dark picture and on a light one). A sender cannot choose a colour, so cannot draw in the colour
of somebody else.

## 5. Life of a segment

A segment is drawn with the time of its points (a still reader draws it whole at once, §7) and **fades
out three seconds after it was received**, linearly over the last 600 ms. Nothing is kept after that.
A screen draws at most **400 segments at once** (all senders together); when more arrive, the oldest are
dropped first.

## 6. Who, how fast, and the room's switch

- **Who:** any member of the call, the host and the viewers alike (`who` = member in the registry).
- **Rate:** at most **5 segments per second per sender per room**, counted by the receiver, so at most 120
  points per second ([call-events.md](call-events.md) §3.2). Segments over the rate are dropped; the rest of the
  sender's line is still drawn. A sender SHOULD send a segment of up to 12 points about every 200 ms.
- **Size:** the whole message MUST NOT exceed 512 bytes.
- **Switch:** the room switch `scrawl` ([call-events.md](call-events.md) §5) turns drawing off for the room. Only a
  moderator of the room sets it. While it is off no node draws a scrawl, and a node does not send one.
- **Each viewer** also has a local switch that hides scrawls on their own screen. It is not an event and
  is never sent.

## 7. Still view

When the system asks for reduced motion, or the user has turned motion off in the app (`.still`), a
scrawl is drawn **whole and at once**, without the time of its points, and disappears after the same
three seconds without fading. Nothing flashes.

## 8. An older reader

An older node does not know the kind `scrawl` and ignores it ([call-events.md](call-events.md) §8). It draws
nothing and refuses nothing.
