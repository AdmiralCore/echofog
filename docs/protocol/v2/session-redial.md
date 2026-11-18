# Open on a session without a live path: one redial (NET-REDIAL-1)

Status: draft for NET-REDIAL-1. Class A (a session's lifetime, dial rate, resource limits). Local behaviour of the node: **no frame,
no field, no wire number changes**; nothing here is visible to a peer except a dial that the peer would see anyway.

## 1. The defect
When every path of a session has failed, the session lives on for `NoPathGrace` (60 s, mux) so that a repair can attach a new path
(wire.md §8). During that time `Runtime.Open` still takes the session from the table (it is not `Done`, not `GoingAway`), `OpenStream`
answers `ErrNoPath`, and `Open` returns "mux: session has no live path" to the caller: after a lost network a user gets an error
for up to a minute on opening a chat or a call although a new session could be dialled.

## 2. Rule
`Runtime.Open`, when `service.Open` fails with `mux.ErrNoPath` **and** the session confirms it has no live path (`Session.Paths()` says
none), does this **at most once per call**:
1. **drops the dead session from the table** (only if the table still holds that very session) and ends it with a GOAWAY in the
   background, as the table does for an evicted one; its repair, if one is under way, is abandoned: the new session replaces it;
2. dials again through the ordinary road (`established` → `Table.Get` → `dial`): the same route policy, carrier plan, dial limits, session
   limit and eviction as any first `Open`. Nothing is skipped and nothing is added to the wire;
3. returns the new stream, or the dial's own error, or `ErrNoPath` if the redial is refused (§3).
The redial uses the caller's `DialOpt` (card, carrier, relay choice, local identity) unchanged. A caller that gave no card uses the
latest card of the book, as without a session.

## 3. Limits
- **Once per call:** the second `ErrNoPath` in one `Open` is returned (no loop).
- **Per peer gap:** a redial of the same peer is refused for `redialGap` (5 s) after the last one (the node's clock). A network that
  flaps (every new session loses its path at once) therefore costs at most one dial per peer per 5 s from `Open`, not one per call.
  A refused redial returns `ErrNoPath` unchanged.
- **Bounded memory:** the table of last redials holds at most 256 peers (oldest dropped); it keeps a time and a peer ID only.
- The session limit, the per-host and global handshake limits, the happy-eyeballs plan and the privacy modes (anonymous, proxy, VPN
  exit) are those of a first dial: the redial is the same call.

## 4. Why here and not in `sessionUsable`
`sessionUsable` also decides duplicate-session resolution, accept of a simultaneous dial and the idle sweeper; a session whose paths are
momentarily all failed is still **repairable** and the other sides of the node (repair, `OnPathFailing`) rely on it staying in the table.
Making it "unusable" there would let any of those callers discard a recovering session. The caller that is told `ErrNoPath` is the one that
has a reason to give up on it, so the decision is made in `Open`, narrowly, and only when the caller actually needs a stream.

## 5. Security review
| # | Abuse case | Answer |
|---|---|---|
| 1 | A hostile peer keeps killing paths so that every `Open` redials it (dial amplification, load on the peer) | once per call; 5 s gap per peer; the redial is an ordinary dial with its limits |
| 2 | Redial loop | one retry per call; the gap |
| 3 | Dropping a good session by mistake | only after `OpenStream` said `ErrNoPath` **and** `Paths()` shows no path; dropped only if the table entry is that session |
| 4 | Bypass of limits or privacy (route policy, anonymous mode, proxy) | redial = `established` again; no new code path to the network |
| 5 | Leak of a session (resources) | the dropped session gets GOAWAY; the new one is subject to the table's limit and eviction |
| 6 | Memory growth of the gap table | 256 entries, time + peer ID only |
| 7 | Races (a repair attaches a path at the same time) | the check and the drop are one table operation on that session; a repaired session that is dropped is replaced, never shared |
| 8 | Information to a peer | none new: a dial the peer would see for an `Open` without a session |
Residual: a path that comes back within the grace is not used if the user opened in that moment (the new session replaces it).

## 6. Tests (red first)
Session without paths → `Open` returns a stream on a new session (not `ErrNoPath`), the old session leaves the table and ends; a second
redial of the same peer inside the gap is refused (`ErrNoPath`) and dials nothing; a session with a live path is never redialled;
only that session is dropped (another peer's untouched); the gap table is bounded; mutations: no retry, no gap, no `Paths()` check.
