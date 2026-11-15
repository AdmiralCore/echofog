# Pixel wall: a canvas every space paints together

Status: **application-layer record, version 1** (MSG-FUN-2). This document defines a shared canvas of a
group (a "space") on which every member may place one pixel every N minutes, in the style of r/place,
and the timelapse of how it grew. It adds one **kind of event** to the conversation log
([conversation-log.md](../../../echofog-core-oss/docs/design/conversation-log.md) §2.5): no frame, no
service, no server. The event is sealed and authenticated by chat/2 like every other event of the log,
travels in `PersonalMessageProto.conv_event` ([services.md](services.md) §4.3), and is merged by the
same sync.

The wall is a record of the log but **not a message**: it never appears in the feed, in search, in
threads, in the unread counters or in the "last message" of a conversation.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted as
described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. The event

Kind `pixel` = **11** (`convlog.KindPixel`). Its body is a protobuf `PixelBody` (`convlog.proto`):

```proto
message PixelBody {
  oneof op {
    PixelSet set = 1;   // one pixel
    PixelCfg cfg = 2;   // the wall's settings
  }
}
message PixelSet { uint32 x = 1; uint32 y = 2; uint32 color = 3; }
message PixelCfg {
  bool   enabled       = 1;
  uint32 width         = 2;  // 8..256
  uint32 height        = 3;  // 8..256
  uint32 interval_secs = 4;  // 10..86400: the least time between two pixels of one member
}
```

- A body is at most **64 bytes**. A body that does not decode, has neither member, has both, or has a
  value outside the ranges of this section is **bad**: the event is kept without effect (the log's
  `ErrBadBody` rule), never counted.
- `color` is an index 0..15 into the **palette** of §2. The palette is part of the format; the wall never
  carries colours of its own.
- `x` is a column and `y` a row, from the top left, `x < width`, `y < height` of the settings in force
  for the event (§4). A suggested start is 128 × 128 and 300 s.
- The event's channel is the main one. Neither `target`, `reply_to` nor `thread` is used; if present they
  are ignored.

## 2. The palette

Sixteen colours, fixed forever (a new palette would be a new version of this document):

| 0 | 1 | 2 | 3 | 4 | 5 | 6 | 7 |
|---|---|---|---|---|---|---|---|
| `#FFFFFF` | `#E4E4E4` | `#888888` | `#222222` | `#FFA7D1` | `#E50000` | `#E59500` | `#A06A42` |

| 8 | 9 | 10 | 11 | 12 | 13 | 14 | 15 |
|---|---|---|---|---|---|---|---|
| `#E5D900` | `#94E044` | `#02BE01` | `#00D3DD` | `#0083C7` | `#0000EA` | `#CF6EE4` | `#820080` |

A cell nobody has painted is **empty** (not colour 0): readers draw it as the wall's background.

## 3. Who may do what

The receiver judges, from its own log; what the sender's interface says counts for nothing.

- A **pixel** (`set`) needs the right to write in the main channel of the group at the event's place in the
  log (`RightsIn`, the right to send; a member in a timeout may not). The author MUST be a member then.
  Anyone else: the event is kept without effect.
- The **settings** (`cfg`) need the right to manage the group's channels (`Manage`). Anyone else: kept
  without effect.
- A **closed** group ([conversation-log.md](../../../echofog-core-oss/docs/design/conversation-log.md)
  §2.5, `group.close`) takes only what its close vector names: no new pixel and no new settings.
- A wall exists once a valid `cfg` with `enabled` was accepted. Before that, and while the latest `cfg`
  in force is disabled, a `set` is not counted.

## 4. The state is a function of the set of events

The wall a reader shows MUST be the same on every device that holds the same set of events, **whatever
the order they arrived in**. It is computed like this and never from arrival time:

1. Take the pixel events that passed the rights of §3 and are well formed. Sort them by
   **(lamport, event id)**, the log's own total order ([conversation-log.md](../../../echofog-core-oss/docs/design/conversation-log.md) §2.3).
2. The **settings in force** for an event are the latest valid `cfg` before it in that order. A `set` with
   no `cfg` before it, or whose settings are disabled, or with `x ≥ width`, `y ≥ height` or `color ≥ 16`
   of those settings, is **not counted**.
3. The **rate rule.** Take one author's `set` events in the order of their `seq`. Walk them: the first is
   counted; each next one is counted only if its `ts_ms` is at least `interval_secs × 1000` after the
   `ts_ms` of the author's last **counted** one (interval of the settings in force for the event being
   judged). A `set` that is not counted is skipped and does not move the clock. At most **4096** `set`
   events of one author are counted in one group; the rest are not counted.
4. The **wall** is a grid of the size of the latest valid `cfg`. Each cell takes the colour of the **last
   counted `set`** for it in the order of step 1; cells nobody painted are empty. A `set` outside the
   latest size is kept in the history and not drawn.
5. The **timelapse** is the counted `set` events in the order of step 1; frame *k* is the wall after the
   first *k* of them. Scrubbing to a frame draws exactly that.

The last writer is decided by the event's `lamport` and id, never by the time the event came in. A
receiver that gets an earlier event late changes the wall and the timelapse accordingly.

Every number a sender writes is a claim the receiver checks: ten pixels written within one interval are
accepted into the log (it is an append-only record) but **one is counted**.

## 5. Budgets

- **Stored.** A receiver keeps at most **8192** pixel events (`set` and `cfg`) per author per group; a
  further one is refused and not stored, so a spammer cannot grow the log past this. Of them at most 64
  are `cfg`. The limit counts events kept without effect too.
- **Freshness of a pushed pixel.** A `set` that arrives live (a push, not a sync page or an imported
  history) and whose `ts_ms` is more than **5 minutes** from the receiver's clock is kept without effect;
  history that comes by sync or by a group file is not judged by the receiver's clock, as it is old by
  nature. (A member who withholds events and hands them over in a sync can still back-date a chain; the
  harm is bounded by the 4096 counted `set` events of step 3, and the log shows who wrote them.)
- **Size.** 64 bytes of body; an event is far below the log's 64 KiB limit.

## 6. What an older client does

Kind 11 is unknown to a client without this document. It follows [versioning.md](versioning.md) §3.9: it
**stores** the event, **syncs** it and **forwards it byte for byte with its signature**, and shows
nothing for it (or the neutral placeholder; no build of this family shows pixel events as chat
messages). It does not count the pixels, so its wall is empty. A client that does not know the kind
limits the events of an unknown kind per author (1000), as it does for every kind it does not know; that
is a limit of the old client and does not change the log of the others.

The event never changes the **last message**, the **unread counters**, the history of a channel or a
thread, or what search finds.

## 7. The picture and the timelapse

A reader draws the wall at any whole scale 1..16 and MAY export it as a PNG of `width × scale` by
`height × scale` pixels in the palette of §2, empty cells in the background colour. The timelapse is
played or scrubbed over the frames of §4; a reader MUST NOT animate it by default when the person asked
for less motion, and MUST NOT redraw more than three times a second while playing.

## 8. Vectors

`vectors/convlog.json` holds a signed `pixel-cfg` and a signed `pixel-set` event (added to the existing
events; nothing in them changed).
