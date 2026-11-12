# Doodles: vector strokes in a message

Status: **application-layer format, version 1** (MSG-FUN-1). This document defines the optional
drawing that travels inside a chat message. It is not a wire-protocol layer: the bytes are the
`metadata` string of a `convlog.MsgBody` (field 3), the body of a `convlog.Event`, and that event is
what `PersonalMessageProto.conv_event` (field 9) carries ([services.md](services.md) §4.3, and the
conversation log itself in
[conversation-log.md](../../../echofog-core-oss/docs/design/conversation-log.md) §4). The event is
already sealed and authenticated by chat/2. Nothing new is sent on the wire, and no server stores or
inspects it.

The same format is reused later by the pixel wall (MSG-FUN-2), doodles over a stream (MSG-FUN-4),
voice with a drawing (MSG-FUN-5) and stickers made from drawings (MSG-FUN-6). Those features add
their own outer envelopes; the stroke format below stays the same.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be
interpreted as described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. Where a drawing lives

The drawing is the `metadata` string of a `convlog.MsgBody` (field 3 of the `MSG` body in
`internal/services/convlog/convlog.proto`). The `MsgBody` is `convlog.Event.body`, and the event
travels in `PersonalMessageProto.conv_event` (field 9, [services.md](services.md) §4.3). It is
**not** `PersonalMessageProto.metadata` (field 6): that field belongs to the v1 envelope and carries
other things. The conversation log's `MSG` body has always had `metadata`; this format only gives it
a meaning.

The string is OPTIONAL. A drawing is a JSON object under the key `doodle`:

```json
{"doodle":{"v":1,"layer":0,"strokes":[
  {"t":0,"w":8,"c":3,"tool":"pen","p":"AAEA8A..."}
]}}
```

- The metadata of a drawing MUST be a JSON object with exactly one `doodle` member at the top level.
  Other top-level members are reserved and MUST be ignored, so a later feature can share the field.
  The tone of the text is such a member ([tones.md](tones.md)); it never changes the drawing.
- A client that does not know `doodle`, or cannot parse it, MUST show the message's `text` as an
  ordinary text message. It MUST NOT show an error or drop the message. The same rule covers an
  older client, an unsupported `v`, a malformed block and a `ref` the client cannot fetch.
- A layer that only has `ref` (its strokes are in a file this client cannot fetch) MUST NOT be
  drawn as a blank canvas and MUST NOT be offered for an edit. The client shows the fallback text,
  or a clear line such as "drawing attached" in its place.
- `text` is REQUIRED and MUST be non-empty: it is the plain fallback ("Doodle", "Рисунок", or a
  caption the sender typed). Clients that understand the block show the drawing and MAY hide the
  fallback text; they MUST keep it in the log.
- The whole metadata string of a drawing MUST be at most **4096 bytes** (the "inline budget"). A
  bigger drawing MUST be sent as a file and referenced from `metadata` with `ref` (§6), or the
  sender refuses to send it. This task implements the inline form and the validation of `ref`; the
  file form itself is left to files/2 (see §11).

The content is authenticated as part of the message but is not trusted: a reader MUST validate every
number and bound before allocating memory or drawing (§7).

## 2. Coordinates and palette

A drawing is a vector, not a picture. It is laid out on a fixed integer grid, independent of the
screen size:

```
width  W = 1024
height H = 768
x: 0 .. 1023, left to right
y: 0 .. 767, top to bottom
```

Coordinates are integers in this grid. A client maps the grid to its canvas; it MUST preserve the
4:3 aspect ratio and MUST NOT stretch the picture because of a different window size.

Colours come from a fixed community palette so that a drawing looks the same everywhere. `c` is an
index into it:

| c | colour | c | colour |
|---|---|---|---|
| 0 | `#1b1b1f` ink | 6 | `#2f6fed` blue |
| 1 | `#ffffff` paper | 7 | `#8b5cf6` violet |
| 2 | `#e5484d` red | 8 | `#0ea5a4` teal |
| 3 | `#f5a524` amber | 9 | `#65a30d` green |
| 4 | `#f2d14e` yellow | 10 | `#a16207` brown |
| 5 | `#ec4899` pink | 11 | `#6b7280` grey |

A community MAY theme the palette later; the index stays the same, so a drawing keeps its meaning
when it moves between communities.

## 3. Strokes

A drawing is an ordered list of strokes:

```json
{"t":0,"w":8,"c":3,"tool":"pen","p":"..."}
```

| Field | Type | Meaning |
|---|---|---|
| `t` | integer | start time in milliseconds from the start of this layer, `0 .. 300000` |
| `w` | integer | line width in grid units, `1 .. 64` |
| `c` | integer | palette index `0 .. 11` (ignored by `eraser`) |
| `tool` | string | `pen` (default when absent) or `eraser` |
| `p` | string | the points, §4 |

Strokes MUST be sorted by `t`; two strokes with the same `t` keep their array order. The order is
part of the drawing: a stroke drawn later covers an earlier one.

An `eraser` stroke removes paint of its own layer only. Lower layers stay visible through the hole;
an eraser never erases another layer.

## 4. Points and delta encoding

A stroke has one or more points. A point is `(t, x, y, pressure)`:

- `t` — milliseconds, same base as the stroke's `t`, non-decreasing within the stroke; the first
  point's `t` equals the stroke's `t`;
- `x`, `y` — grid coordinates, `0 .. 1023` and `0 .. 767`;
- `pressure` — `0 .. 255`, `128` when the device has no pressure sensor.

The points are stored deltas, not absolute numbers:

1. Write the first point as four values: `t, x, y, pressure` (all absolute, all non-negative).
2. Write every following point as four deltas: `t_n − t_{n−1}`, `x_n − x_{n−1}`, `y_n − y_{n−1}`,
   `pressure_n − pressure_{n−1}`. The time delta is never negative.
3. Map each integer to a zig-zag unsigned integer: `0 → 0`, `−1 → 1`, `1 → 2`, `−2 → 3`, … .
4. Encode the unsigned integers as unsigned LEB128 varints (7 bits per byte, low bits first, the
   high bit says "more").
5. Concatenate the varints and encode the bytes with base64url without padding (`-` and `_`, no
   `=`). The result is the `p` string.

A decoder MUST reject a varint longer than 10 bytes, a value above 2^63−1, a truncated string, a
non-canonical base64url string, a negative time delta, and any point outside the grid.

The delta form keeps a typical stroke of 100 points near 100–200 bytes, so a small doodle fits in
one message. It is deterministic: the same points always produce the same `p`.

## 5. Layers: an edit is a new message

The original drawing is layer `0`. An edit is **a new message** that refers to the original; the
original message is never modified, edited or deleted by the edit.

```json
{"doodle":{"v":1,"base":"<original message id>","layer":2,"strokes":[...]}}
```

- `base` — the message id (32 lowercase hex characters) of the original, layer-0 message. It is
  present exactly when `layer > 0`.
- `layer` — `0` for the original, `1 .. 7` for edits. At most **8 layers** in a chain.
- The strokes of a layer are drawn on top of the previous layers, in layer order.
- A layer MUST NOT change the base layer's strokes. There is no "remove a stroke from another
  layer"; an eraser only cuts through its own layer.
- The chain is flat: every edit names the original, not the previous edit. This keeps the order
  independent of the order in which messages arrived.
- A message whose `layer` is above `0` but whose `base` is absent, unknown, not a drawing, or not a
  layer-0 message is invalid. A sender MUST refuse to send it; a reader MUST show its text.

**Order.** All layers of one drawing are ordered by `layer` ascending, and, when two messages claim
the same layer, by message id ascending (byte-wise comparison of the lowercase hex strings). This
order is total and depends only on the messages, so two clients that read the same history in any
order show the same picture. Clients that add a layer choose `max(layer) + 1`; a duplicate layer
number is allowed and still resolves deterministically, but a sender SHOULD avoid it. When the
chain already has 8 layers, a client MUST NOT offer to add another.

A client MAY show the chain as a strip of frames: touch the original, then each layer. The current
frame is a local UI choice; it never changes the message history.

## 6. A drawing too big for the inline budget

When the encoded `doodle` block would exceed 4096 bytes, the sender MAY send the stroke JSON as a
file (files/2) and put a reference in `metadata`:

```json
{"doodle":{"v":1,"base":"<id>","layer":1,"ref":{"id":"<transfer id>","name":"doodle.fogd","size":12345,"root":"<hex merkle root>"}}}
```

`ref` replaces `strokes`; both MUST NOT be present at once. `id`, `name` and `root` name the file
transfer in the same chat; `size` is its size. The file holds the same layer object (`v`, `base`,
`layer`, `strokes`) as UTF-8 JSON, optionally gzip-compressed with the `.fogd` name.

A reader that cannot fetch the file, or does not support `ref`, shows the fallback text or the clear
"drawing attached" line of §1; it never paints an empty canvas. A reader that does fetch it applies
the same limits and validation as for an inline layer. `ref` is defined here so that a later task can
add the file path without changing the format; this task only validates its shape.

## 7. Limits and what happens when one is exceeded

| Limit | Value | When exceeded |
|---|---|---|
| layers in a chain | 8 (0..7) | sender refuses; reader ignores the extra layer as a drawing (shows text) |
| strokes per layer | 64 | sender refuses; reader ignores the layer |
| points in one stroke | 512 | sender refuses; reader ignores the layer |
| points in one layer | 2048 | sender refuses; reader ignores the layer |
| metadata string | 4096 bytes | sender refuses (or uses `ref`); reader shows text |
| layer duration | 300000 ms | sender clamps the last point; reader ignores the layer |
| point rate, sender | ≤ 60 points/s per stroke, ≤ 240 points/s per layer | the sender samples/coalesces; the receiver MAY ignore a faster layer |
| stroke width | 1..64 grid units | sender clamps; reader ignores the layer |
| colour index | 0..11 | sender clamps; reader ignores the layer |

Refusal means a clear local error, never a crash and never a partial message: the drawing stays in
the editor so that the sender can undo or clear it. A reader's "ignore the layer" means it shows the
message text instead, as for an unknown block.

The limits are deliberately small: a drawing must stay a few kilobytes, so it travels in the same
message as a text and costs nothing extra on the network. The point rate is enforced by the sender
(there is no server to ask); the counts above are what a reader can check without a clock.

## 8. Playback

"Play it as it was drawn" is local animation over `t`, and it is deterministic:

1. Start with layer 0 at offset 0.
2. For each following layer in the order of §5, its offset is the previous layer's offset plus the
   previous layer's duration plus a **300 ms** pause. A layer's duration is the largest point `t`
   in it (0 for an empty layer).
3. At playback time `T`, layer `L` shows its strokes whose start `t` is at most `T − offset(L)`;
   a stroke that has started shows its points with point `t` at most `T − offset(L)`. A point is
   drawn when its time comes; the line grows.
4. At the end (`T` ≥ the last offset plus duration) the whole picture is visible.

The animation depends only on the messages and `T`; a re-read or a second client produces the same
frames. It is a view: a client MAY instead show the finished picture at once.

**Reduce motion.** When the system asks for reduced motion (`prefers-reduced-motion: reduce`), or
the user has turned on the client's own **reduce motion** switch in the settings, a client MUST NOT
start playback automatically; it MUST show the finished picture and MAY offer a "play" button. Either
setting only disables the automatic start; a deliberate press still plays. The same rule applies to
any other animation in [E23].

## 9. Reading and sending: the rules in one place

A receiver, in order:

1. Reads `metadata`; if it is empty or has no `doodle` member — plain text.
2. Parses the object; on any error, unsupported `v` or failed limit — plain text.
3. For `layer > 0`, checks that `base` is the id of a known layer-0 drawing in this chat. If not —
   plain text.
4. Validates every stroke and point before drawing; malformed ones make the layer plain text, not a
   partial picture.
5. Orders the layers as in §5 and draws them; a `ref` it cannot fetch is plain text or the
   "drawing attached" line, not an empty canvas.

A sender, before sending:

1. Builds the layer with at most the limits of §7 and a non-empty fallback `text`.
2. For `layer > 0`, sets `base` to the original message id and checks the chain has fewer than 8
   layers.
3. Encodes the points, checks the 4096-byte budget, and refuses to send an invalid or oversized
   block. The editor keeps the drawing so that nothing is lost.

The core (`pkg/api/node`) checks the same limits on send. It does not rewrite a layer's strokes:
what a sender drew is what the recipients receive, and the original message is not touched.

## 10. Example

A small red line, two points, no pressure sensor:

```json
{"doodle":{"v":1,"layer":0,"strokes":[
  {"t":0,"w":6,"c":2,"tool":"pen","p":"ABAAgAICMAAA"}
]}}
```

`p` decodes to absolute `(0, 8, 0, 128)` and the delta `(+1, +24, +0, +0)` — two points a little
apart in x.

## 11. Not in this version

- Fetching `ref` (the file path) and compression details beyond the `.fogd` name.
- The community palette override and per-community themes.
- Strokes over a live stream (MSG-FUN-4), where the same points are carried by the call channel and
  fade after a few seconds, not by a chat message.
- Voice with a drawing (MSG-FUN-5): its timestamps are relative to the recording, so it needs a
  second time axis; the stroke format is unchanged.
- Stickers (MSG-FUN-6): a drawing becomes an asset of the community; that is a separate object.
- Any server-side storage, search or moderation of drawings: there is none, the journal is local
  and the message travels peer to peer.
