# The door of a voice room: threats and the test that closes each

Companion of [services.md](services.md) §9.4 (MSG-KNOCK-1b). Every row is *an attack → why it does not
pass → the test that fails if it does*. The first block is the list of probes found by the four
acceptance reviews of MSG-KNOCK-1 (`reports/MSG-KNOCK-1-accept.md`): each of them is a test of this
design too, because the design must not need a fifth fix. The tests are written first (red) when the
code task is issued; their names here are the names to use.

**Scope.** The call layer's coordinator, the call announcement, the knock and `admit` messages, the join
signal, the tree manifest. **Assets.** The media of a call (what is said, shown, shared), the media key,
the people's presence in a call. **Trust anchors.** The coordinator of the call (it holds the key and seats
people: a malicious coordinator can seat anybody and is out of this model, as in §9.3), and the starter and
moderators (they decide who comes in). **Adversaries.** A member of the group who is not let in; a member
with a modified client; a relay on the path; a person with an old client; a person who was let in once.

Notation: *starter* — the member whose announcement the call id commits to; *opener* — the starter or a
moderator; *seat* — the coordinator's record that a peer is inside.

## A. Probes of the four acceptance reviews

| # | Attack (probe) | Why it does not pass | Test |
|---|---|---|---|
| A1 | A member who is not in the call sends `alive`, knocks, and answers its own knock (or sends `admit` by wire) so that it counts as inside (review 1, finding 1) | There is no "inside" derived from anything a member sends. Inside is a **seat**; a seat comes only from a verified ticket at the coordinator (§9.4.1, §9.4.5). A knocker has no right to sign tickets (step 7), and `alive` is liveness only | `TestDoorAliveAndSelfAnswerNeverSeat`, `TestDoorJoinWithOwnTicketIsRefused` |
| A2 | A member forges the announcement `call` with the owner's `o` and the call id copied from the real one, so that its sender is "admitted" (review 1, finding 2) | The call id commits to the starter: an announcement whose id does not recompute from `(sender, g, r, sl)` is dropped (§9.4.3). An announcement is never an admission | `TestDoorForgedCallAnnouncementIsDropped`, `TestDoorAnnouncementIsNeverAnAdmission` |
| A3 | An answer arrives after the 30 s (the timeout fired only lazily) and still opens the door (review 1, finding 3) | The answer is a ticket whose `not_after` is at most 30 s after `issued_at`; the **coordinator** refuses `now > not_after` (step 5). The knocker's own wait is only a UI timer. A ticket is not dropped by anything but time, and time is checked where the key is | `TestDoorTicketAfterItsEndIsRefused`, `TestDoorTicketAtItsLastSecondIsTaken` |
| A4 | A member leaves, the screen still thinks it is admitted, and the return is silently refused or silently accepted (review 1, finding 4) | The seat is removed at once on `leave`, kick and end; return is a new knock and a new ticket. The old ticket's nonce stays taken (§9.4.6) | `TestDoorLeaveRemovesTheSeatAndReturnNeedsANewKnock`, `TestDoorTicketIsNotReusableAfterLeave` |
| A5 | A test names the wrong kind of id (node ID where a peer is wanted) and passes for nothing (review 1, finding 5) | The ticket carries both `peer` (device) and `knocker_node` (account) and the coordinator checks both against the authenticated origin (step 4); vectors fix the lengths | `TestDoorTicketNamesPeerAndNode`, vector cases `for-another-device`, `for-another-account` |
| A6 | Data races on `g.Knock`, `g.in` read outside the lock (review 1, finding 7) | There is no door state shared between announcements and the check: the check reads the coordinator's seat table only (one owner, one lock); the opener's queue is its own structure | the `-race` runs of `TestDoorConcurrentKnocksAnswersAndJoins` |
| A7 | 401 `knockcancel` messages for rooms that have no call fill the door book, evict a live door, and `AllowCallJoin` falls open (review 2, finding 1) | There is no door book. A door is a flag of the call record at the coordinator; **no record means shut**. `knockcancel` of a knock that is not waiting is silence and creates nothing (§9.4.7) | `TestDoorKnockCancelFloodCreatesNoState`, `TestDoorUnknownCallIsShut` |
| A8 | Recreating the record of a room loses the admitted, and the door refuses everybody (DoS) (review 2) | The seats are the call layer's members; they do not live in a cache that can be recreated by an announcement. A second announcement of the same id makes no second record (§9.4.3) | `TestDoorSeatsSurviveAnnouncementsOfTheSameCall` |
| A9 | An `alive` sent before the door was on later counts as inside (review 2, finding 2) | The door is set at the start of the call and does not turn on later; there is no seeding from `alive` at all | `TestDoorAliveBeforeNeverSeats` |
| A10 | A second record with the same call id and no door makes the coordinator say "open" in some of the checks (map order) (review 3, finding 1) | One record per call id, bound to the starter by the id itself; an announcement that does not commit to its sender never creates a record; the verdict is the seat table's, not a search over records | `TestDoorSecondRecordWithTheSameIDChangesNothing`, `TestDoorVerdictIsDeterministic` (100 runs) |
| A11 | A member without `Manage` sends `call` without `n` and the next call of the room starts without a door (review 3, finding 2) | The door is the starter's choice for **its own call**; nobody else starts that call. Another member's `call` makes another call (another id) with its own door. A room's setting is only a default of the starter's client | `TestDoorAMemberCannotTakeAnotherCallsDoorDown`, `TestDoorRoomDefaultOnlyFeedsTheStartersClient` |
| A12 | `rcfg` seeds only the starter after a remote moderator turns the door on, so everyone else loses their place (review 3, finding 3) | There is no `rcfg` and no turning a door on during a call (§9.4.12) | `TestDoorDoesNotChangeDuringACall` |
| A13 | A node that never heard the room's setting starts a call and keeps its door off for the whole call; honest members cannot enter, and the coordinator is open (review 4, finding 1) | The door is carried **by the call** (`dv`, the manifest's `door`), not by a setting a node must have heard. A node that starts the call decides it; a member that reads an unknown door reads it as on (§9.4.6, §9.4.10) | `TestDoorCallCarriesItsDoorToEveryNode`, `TestDoorUnknownVersionIsADoor` |
| A14 | A door switched on late leaves the room audible under the invite's key for the 2–10 s of the key switch (review 4, finding 2) | A door call has a random key **from its first seat** and never uses the invite's key; the door cannot be switched on late | `TestDoorCallNeverSealsWithTheInvitesKey` |
| A15 | The text promises that a timeout or `knockcancel` removes an admission, and the code does not (review 4, finding 3) | The text says what is true: a timeout and `knockcancel` drop the **waiting knock**; leave, kick and end remove a **seat** (§9.4.6–§9.4.7) | the spec review; `TestDoorTimeoutAndCancelDropOnlyTheWaitingKnock` |
| A16 | Pre-existing: 512 live calls in the call book refuse new calls (review 3, finding 5) | Unchanged and not opened by the door: no record means shut. Residual (R6) | — |

## B. Attacks the new design adds

| # | Attack | Why it does not pass | Test |
|---|---|---|---|
| B1 | **Replay** of a ticket that was already used, by the knocker | The `nonce` is taken at the first seat and stays taken until `not_after + 5 s` (step 6) | `TestDoorTicketReplayIsRefused`, vector `replay` |
| B2 | A ticket for **another peer**, presented by an outsider who got hold of it | `peer` and `knocker_node` must equal the authenticated origin of the join (step 4); the join is signed by the origin | `TestDoorTicketForAnotherPeerIsRefused`, vectors `for-another-device`, `for-another-account` |
| B3 | A ticket **after its end** | Step 5, `now ≤ not_after`, no grace; a lifetime above 30 s is malformed (step 2) | `TestDoorExpiredTicketIsRefused`, vectors `expired`, `life-of-31-seconds` |
| B4 | A ticket of **another call** or another room, same group | `call_id`, `group`, `room` must be this call's (step 3); the id is bound to the starter | `TestDoorTicketForAnotherCallOrRoomIsRefused`, vectors `another-call`, `another-room` |
| B5 | **Entering a foreign call id**: a join with a ticket for a call the coordinator does not lead, or a call that does not exist | A coordinator that does not lead the id has nothing to verify against and stays silent; a call that is not there is silence (§9.4.8) | `TestDoorJoinToUnknownCallIsSilence` |
| B6 | **Entering after leaving** with the same ticket, within 30 s | Nonce taken (B1); the seat was removed by `leave` (A4) | `TestDoorTicketIsNotReusableAfterLeave` |
| B7 | **Race of two openers**: starter and a moderator both answer, the knocker gets two tickets, or the knocker joins twice at once | One seat per peer: the second join is the idempotent join of a seated peer with the same per-call signing key and changes nothing; two different nonces are two valid tickets, never two seats | `TestDoorTwoOpenersOneSeat`, `TestDoorConcurrentJoinsOneSeat` |
| B8 | **Knock flood** to exhaust the opener's queue or screen | 1 knock per 20 s per person per room, 16 waiting per call, 8 knock messages per second per node, a waiting knock lives 30 s, memory only (§9.4.7); the receiver drops the excess and a modified sender gains nothing | `TestDoorKnockRatePerKnocker`, `TestDoorQueueCeiling`, `TestDoorKnockTTL`, `TestDoorKnockBucketPerNode` (a client that sends ten times the limit: no more than the limit is queued and memory is flat) |
| B9 | **No key before a ticket**: ask the coordinator for the media key, join with the invite's proof, heartbeat, or relay a unit | No seat, no member: no key, no manifest, no relayed unit (§9.4.6); the invite's proof carries no authority | `TestDoorNoKeyBeforeATicket`, `TestDoorInviteProofAloneIsRefused` |
| B10 | A member **who is not the starter or a moderator** signs a ticket for itself or a friend | Step 7: only the starter (by the id) or a moderator (by the coordinator's group log) opens; vector `signer-is-no-one` | `TestDoorTicketFromAMemberIsRefused` |
| B11 | A forged `admit` from a member to the knocker (to make it send a join, or to make the opener look like it opened) | The knocker accepts `admit` only from the starter or a moderator by its own group log, with its own peer and node in the ticket; whatever it sends is refused at the coordinator anyway | `TestDoorKnockerIgnoresAdmitFromAMember` |
| B12 | **Forging the starter**: announce a call under an id that commits to somebody else | The id recomputes from the *sender* (§9.4.3); vector `same_inputs_other_starter` | `TestDoorCallIDCommitsToTheStarter` |
| B13 | **Garbage tickets** to burn the coordinator's CPU or fill the nonce table | Cheap checks first, the signature last; a nonce is recorded only after a successful verification, by an authorized opener; one ticket join per peer per 2 s; 8 refusals in 60 s silence the peer for 60 s | `TestDoorGarbageTicketsCostLittle`, `TestDoorRefusedJoinsAreRateLimited` |
| B14 | An opener with a **wrong clock** issues a ticket valid for hours | A lifetime above 30 s is malformed whoever signs; `issued_at` more than 5 s ahead of the coordinator is refused; vectors `life-of-31-seconds`, `dated-six-seconds-ahead` | `TestDoorLifetimeAndSkew` |
| B15 | **Coordinator change**: replay a used ticket to the new coordinator, or an outsider claims a seat after the old coordinator left | The new coordinator takes the seats of the last verified manifest only and takes **no ticket for 30 s**, so a replay inside the ticket's life cannot land; an outsider is not in the manifest | `TestDoorHandoverKeepsSeatsAndTakesNoTicketFor30s`, `TestDoorElectionOnlyAmongDoorCapableSeats` |
| B16 | A **relay on the path** reads, alters, or uses the ticket | The `admit` is sealed to the knocker; the join is signed by its origin; a ticket is signed by the opener; it names the peer: altering breaks the signature, using it needs the peer's session | `TestDoorRelayedJoinCarriesTheOriginsIdentity` |
| B17 | **Old client** joins a door call | No ticket: refused in silence (§9.4.10); it is never elected | `TestDoorOldClientJoinIsRefused` |
| B18 | **Downgrade**: an unknown `dv`/`door`/`ver` to make a node think there is no door | Unknown `dv` or `door` reads as a door; unknown `ver` of a ticket is a refusal | `TestDoorUnknownVersionIsADoor`, vector `unknown-version` |
| B19 | An **oracle**: tell apart "door", "no such call", "not a member", "expired", "declined", by timing or by a reply | Every refusal is silence (§9.4.8); there is no `deny`; counters keep no ids | `TestDoorRefusalsLookTheSame` (the knocker's observable events are equal over all refusal causes) |
| B20 | **The door outlives the call**, or a restart leaves a door or a seat | Everything is memory and ends with the call; the room dies with the node | `TestDoorEndOfCallClearsEverything`, `TestDoorRestartLeavesNoDoor` |
| B21 | **Return after a dropped link** by someone who was never inside | The grace admits only a peer that **had a seat**, only for 60 s, only after silence — not after `leave` or a kick | `TestDoorReturnGraceOnlyForASeatedPeerAfterSilence` |
| B22 | **Reconnect storm** to the coordinator by a seated peer | An idempotent join of a seated peer costs one lookup and changes nothing | `TestDoorSeatedPeerReconnectIsCheap` |
| B23 | An `admit` or a `knock` that is **larger than the metadata limit**, or carries members the reader does not know, to crash or confuse the parser | A message above 1024 bytes is dropped before parsing; unknown members are ignored whole (call-events.md §1); the ticket is base64url and the longest `admit` fits | `TestDoorAdmitFitsTheMetadataLimit`, `TestDoorOversizeAnnouncementIsDropped` |

## C. Residual risks (accepted, written down)

| # | Risk | Why it is accepted / how it is bounded |
|---|---|---|
| R1 | A **malicious coordinator** can seat anybody and hands out the key | Inherent to a coordinator that holds the key (§9.3). The coordinator is the starter first and later a seated, door-capable member; the starter is the one the door protects the call *for* |
| R2 | A **compromised starter or moderator** opens the door to anyone | By definition of who may open. Tickets name a peer and last 30 s, so an opener's one act is one seat |
| R3 | A **demoted moderator** whose demotion the coordinator has not seen opens for a few seconds | The coordinator uses its own copy of the group log; the lag is bounded by the group log's own convergence and by the 30 s of a ticket. No ticket can be recalled (§9.4.4) |
| R4 | The **30 s quiet window** after a coordinator change refuses honest knockers | Fail closed; the knocker knocks again; the window is rare (a coordinator change) and short |
| R5 | The **60 s return grace** keeps a seat for somebody whose link dropped | Only the same authenticated peer returns into it; after the call layer's dead-peer timeout it receives no keys; an explicit leave or kick removes it at once |
| R6 | **512 live calls** refuse new calls (call book limit, not new) | Not opened by the door; unchanged |
| R7 | **Metadata**: the group sees that somebody knocked | The knock is a message in the group; the ticket is not. Accepted for a door in a group room |
| R8 | **Silence** hides an opener's decline from the knocker | A deliberate trade: no oracle (B19) over a clearer "no". The screen says "nobody opened" |

## D. The list of red tests (for the code task)

The names above are the list. Grouped by package:

- `internal/v2/app` (door state, announcement, knock queue): A1, A2, A4, A5, A7–A12, A15, B6, B8, B11, B12,
  B19, B20, plus `TestDoorKnockerIgnoresAdmitFromAMember`, `TestDoorOpenerQueueShowsAtMost16`.
- `internal/services/call` (coordinator: seats, ticket check, key issue, election): A3, A4, A6, A13, A14,
  B1–B5, B7, B9, B10, B13–B18, B21, B22, the vector test over `vectors/door.json` (every case: the
  reference verdict equals the implementation's, in the order of §9.4.5).
- `pkg/api/node` (two real runtimes): "a knocker is let in by the starter and then hears the room", "a
  direct `JoinRoom` without a ticket is refused", "a ticket of another peer is refused", "after `leave` a
  new knock is needed", "the door ends with the call".

Every test is written to fail first on a build with the check removed. Probes of an acceptor of the code
task are added to this list as new rows, never as a patch without a row.
