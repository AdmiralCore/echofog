# Call streams: a `room_sync` older than a stream must not end it

**Черновик.** The rule of §4 was accepted by the architect and is implemented (STREAM-SYNC-1); this text is
still a draft and not part of the specification. §1 describes the code **before** the change. Extends [services.md](../services.md) §9.1 (call/2 signalling). Paths below are under `echofog-core-oss/`.

## 1. The defect

A member that receives a `room_sync` closes every stream it holds that the sync does not list
(`internal/services/call/manager_signaling.go:582-586`). The close also drops the member's wish to watch
(`manager_streams.go:365`). A `room_sync` built **before** a stream started does not list it either. If it
arrives after the stream's tree, the member closes a live stream; the tree brings the stream back later, but
not the watch.

The rule exists for a real case: a `stream_close` that never reached the member.

## 2. The two messages are not ordered

| Message | Way from the coordinator C to a member V | Code |
|---|---|---|
| `stream_announce`, `stream_tree_update`, `stream_close`, heartbeat | flooded down the voice tree: C → R → V; R passes the signed bytes on | `manager_signaling.go:749`, `:73` |
| `room_sync` | one signal from C to V, over C's own session with V | `manager_rooms.go:264` |

Each hop is ordered: one outbox queue per peer, one worker (`media/outbox.go:188`), and on call/2 one signal
stream per device (`internal/v2/call/service.go:429`), read by one goroutine. C → V and C → R → V share no
queue, stream or connection, so nothing orders them. A loss or a stall on C → V alone delays the sync past
the flood.

- **Who is behind a relay.** The coordinator feeds as many members as it declares
  (`tree/voice_tree.go:88`); a member declares 4 when reachable and 2 behind a cone NAT
  (`pkg/node/nat.go:282`), and a coordinator declaring under 2 is raised to 8. Calls of four to six members can
  already have a second level.
- **A member directly under the coordinator** gets both kinds through one queue and one stream on call/2, so
  they keep their order (apart from a re-opened stream, not examined).
- **The 0.3.x v1 transport** opens a new QUIC stream for every message (`internal/network/peer_wrapper.go:93`):
  there even a direct member has no order.

**When a sync is in flight during a running call:** on admission (`manager_rooms.go:261`); as the answer to a
`sync_request` (`manager_signaling.go:534`), which a member sends whenever a heartbeat's stream list or epochs
differ from its own, at most once a second (`:262`, `manager_coordinator.go:845`); and from a new coordinator
to every member at a takeover, right after it floods its stream trees (`manager_coordinator.go:234`).

**Evidence.** By the code above, and by `TestRoom_AStaleRoomSyncKeepsTheWatchedStream`: a room of four, a viewer
behind a relay, the coordinator's real answer to a `sync_request` held back on the direct link only, then
delivered after the stream started and played. It fails today. This was **not** observed between two real
machines.

## 3. Nothing in a sync says how old it is

- The voice epoch does not move when streams start or end.
- A stream manifest's epoch counts changes of that one stream and starts at 1 on every registration
  (`tree/stream_tree.go:84`). An absent stream has none.
- The envelope timestamp is not a generation mark on call/2: `Service.Send` stamps it at transmission
  (`internal/v2/call/service.go:356`), per neighbour.

So "do not close a stream newer than the sync" cannot be written without a new wire field.

## 4. The rule (no wire change)

**A `room_sync` adds and updates streams; it never closes one. A stream is closed by `stream_close`, or,
when that was lost, by the heartbeats of the coordinator the member follows.**

1. For every stream it holds, a member keeps `missing_since` and `missing_count`.
2. On each **accepted** `coordinator_heartbeat` of the coordinator it follows: a stream listed in
   `streams` is cleared; a stream not listed is counted, and `missing_since` is set if empty.
3. Any other evidence that the stream exists (a tree update or a sync that lists it and is taken) clears it.
4. The member closes the stream, as on `stream_close`, when it has been missing from at least **3**
   heartbeats in a row spanning at least **2 s**. No heartbeats, no closing. The count is of one
   coordinator: another one starts it again.
5. **A broadcaster** never closes a stream of its own this way. When a heartbeat lacks one, it registers it
   again at once, at most once in **2 s** (counted from any registration it sent).
6. **A tree further along than the coordinator's.** A member takes a manifest only above the epoch it
   holds, so one that kept an old tree would refuse a tree started anew below it for good (before this change
   the sync removed the old tree first). A coordinator therefore counts a new registration from its clock
   (milliseconds), not from 1. For a coordinator whose clock is behind, and for older ones: when **3**
   heartbeats in a row over at least **2 s** list a held stream at a **lower** epoch, the member takes the coordinator's
   next manifest whatever its epoch. The stream and the watch stay. A broadcaster does the same for its
   own stream as soon as it registers it again.
7. **A stream that ended.** A `room_sync` does not bring back a stream ID the member has seen end (the media
   dispatcher's mark, kept for the newest 256 ended IDs). What the coordinator floods does: a
   `stream_tree_update` or a `stream_announce`.
8. **An ended stream the coordinator still has** (the architect's amendment, 2026-11-30, to point 4 of the decision of 19:30 that
   became item 7). When at least
   **3** heartbeats in a row of the **current** coordinator, over at least **2 s**, list an ended ID, the mark
   is taken off. Only heartbeats of the epoch the member is at count; one that does not list the ID, another
   coordinator or another epoch starts the count again. The heartbeat opens nothing by itself: the stream
   comes back with the next `room_sync` or flooded tree. Without this, a member that led a half of its own
   for a moment (a link silent for about 2 s) closed the coordinator's stream, followed it again, and never
   learnt the stream again: its syncs were refused and nothing made the coordinator flood the tree.

Why heartbeats: they take the same way as the stream's tree and close, hop by hop, so on call/2 they arrive
in order with them (the datagram copy of a heartbeat is not sent on call/2:
`internal/v2/call/sigbridge/sigbridge.go:96`). Where order can still break (a member moved to another voice
parent; the v1 transport), one old heartbeat cannot close a stream: the next heartbeat listing it clears the
count. `streams` is already in the heartbeat (`signaling/signals.go`, `CoordinatorHeartbeat.streams`), so
old and new members mix freely.

**Costs.**

- A lost close is noticed after about 2 s instead of after the next `sync_request` (up to about a second).
- A broadcaster whose stream a new coordinator does not know keeps it and registers it again at once (item
  5). If that first asking is lost, the next goes 2 s later, when viewers may already be ending the stream:
  they then get it back but not their watch.
- A stale sync can bring back a stream the member **never saw end** (it missed the close and the stream).
  The heartbeats end it again after the same 2 s.
- By item 8, a member that ended a stream the coordinator still has gets it again after about 2 s and one
  `sync_request`; the watch, ended with the stream, does not come back by itself.
- A new registration's tree is counted from the coordinator's clock (its epoch starts at the clock's
  milliseconds, not at 1), so members take it at once. Where it still comes below what a member holds (a
  coordinator with an earlier clock, or an older one that starts at 1), item 6 applies and the picture can
  stop for about 2 s. With an older coordinator two trees of one epoch are still possible.

## 5. Rejected: a stream revision on the wire

The coordinator numbers every change of its stream set; `RoomSync` carries the number, each `StreamManifest`
the number it was born at; a sync closes a stream only if it was born at or before the sync's number.
Exact and immediate, and it could also refuse a stale sync that brings a stream back. But the number has to
survive a takeover, and a new coordinator may not have seen the last registration: marks would have to be
`(voice epoch, number)`, with the heartbeat rule still needed for the case it cannot order. Cost: two protobuf
fields, the v1 mapping, vectors, spec text and rules for mixed versions.

## 6. Security

- Closing and rewinding evidence under §4 comes only from a heartbeat accepted from the followed coordinator: flooded,
  signed by its originator, so a relay cannot make one. A forged `room_sync` can no longer close anything.
- A relay can delay or drop the floods of its subtree. Replaying old heartbeats while dropping new ones could
  close a stream there; a relay can already withhold that subtree's media. The replay window was not examined.
- A stranger's `room_sync` and heartbeat, under its own name or under the coordinator's, are refused today
  (`TestRoom_AStrangersSyncAndHeartbeatCloseNoStream`).
- **Not covered, unchanged by this draft:** a member of the call that claims the lead with a higher epoch is
  followed (the failover trust of SEC-CALL-2). Checked: such a member's `room_sync` at epoch + 1 made the
  viewer follow it and closed the watched stream. Under §4 the sync alone would not close it, but the same
  member's heartbeats would after 2 s.

## 7. Tests

`internal/services/call/stream_sync_order_test.go`: the stale sync keeps the watch; a real close ends it; a
lost close is still noticed; a stranger closes nothing. `stream_sync_rule_test.go`, with a clock the test
moves: one old heartbeat, many within 2 s, and silence close nothing; each confirmation and a change of
coordinator start the count again; an older sync revives nothing, a new registration does; an ended stream the
coordinator goes on listing comes back (also after a link that was silent long enough for the member to
take the lead), and nobody else's heartbeats or those of another epoch bring it back; a stream the
coordinator lacks comes back with its viewer still watching; the broadcaster asks at most every 2 s and
keeps its stream.
