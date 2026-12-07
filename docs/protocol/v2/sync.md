# sync/1 — what the devices of one account tell each other

One account key is on every device (variant A, [link.md](link.md)). The devices of an account write to each other with
chat/2: a letter from the account to itself, **sealed for one device** (its own ratchet session), one letter per other device
of the signed list `devices/2` ([objects.md](objects.md) §6), at most 3 of them.

- **Way.** Over a session with that device only. Never the account's mailbox: the first device that fetched it would take what
  another one is meant to open. A device that is away is retried until the term of the letter ends. No delivery receipt is sent
  for it: the answer of the session is the confirmation.
- **Heard** only from a device of the account's own list, other than this one. A letter of this kind from anybody else, or from
  the own account without a listed device, is dropped. It is a wire (it has `metadata`): never shown as a message, never counted
  as a talk with anybody.

## Copy of an outgoing message

`metadata = "fogself1:" ‖ hex(node ID of the contact)`, `conv_event` = the event of the direct chat exactly as it was sent to
the contact (message, edit, delete, reaction). The receiving device takes it into its log of the chat of the account with that
contact; the log checks the signature and the chat id, so a copy can bring nothing the chat could not. Groups are not copied.
Term: 24 hours.

## State

`metadata = "fogsync1:" ‖ JSON`, at most 1024 bytes:

| `k` | other fields | meaning | term |
|---|---|---|---|
| `read` | `t` kind, `i` chat, `c` channel, `e` event id | the chat was read up to the event; never moves back | 24 h |
| `mute` | `t`, `i`, `c`, `u` unix seconds (0: lifted) | silence of a chat | 24 h |
| `rule` | `t`, `i`, `c`, `m` = `all`, `mentions`, `none`, `inherit` | notification rule | 24 h |
| `call` | `call` call id | the call was answered or refused on the sending device: stop ringing; if the invitation has not arrived yet, do not ring when it does | 30 s |
| `ring` | `i` caller node ID, `call` call id, `e` coordinator device ID, `u` unix seconds the invitation was stored | an invitation that rings on the sending device: for a caller with an old device list. The receiver applies its own checks of a caller, and passes it no further | 30 s |

An applied word is not passed on. Rates: at most one `read` a second for a chat (the latest position follows after the pause);
a receiver takes 10 words a second from a device, 40 at once. An unknown `k` is ignored.

## History of the direct chats

A device asks another one of the signed list for what it lacks of a direct chat, one batch at a time. Groups are not part of
it (they come by their ordinary sync), files are not sent (an event carries its preview).

- **Request** — a state word (`fogsync1:`, at most 16 384 bytes for this kind: every lane of both sides fits): `k` = `hist`, `i` = node ID of the contact, `a` = position
  reached (`<lamport>-<hex event id>`, absent at first), `v` = `{hex author ID ‖ hex lane: highest number held without a gap}` (the lane is empty for lane 0).
  Rate of its own: 10 a second, 40 at once. Term of the letter: 60 s.
- **Batch** — `metadata = "foghist1:" ‖ hex(node ID of the contact) ‖ ":" ‖ position of the last event`, `conv_sync` =
  `Sync{Events{conv, events, more}}`. At most 40 KiB of events (a letter holds 49 152 bytes). A device hands out at most
  1 MiB a second to another, 256 KiB at once.
- **What is handed out:** of the events of the last 90 days the newest 5000, oldest first, after the position, without those
  the asker numbers as held, lane by lane.
- **Taken** only if this device asked that device for that chat. Every event is checked as in any sync; none counts as news.
- **Pace and resume:** the next request goes 110 ms after a batch; the position is kept, so a broken pull goes on from it.
  With no answer in 30 s the next listed device is asked; the wait doubles with every request unanswered, up to 32 minutes.
  A batch that could not be written down does not move the position. During a call neither side moves.
- A device asks 10 s after its start when the list has another device.

## Not in this version

Per-device mailbox queues belong to fan-out (MULTIDEVICE-SPEC-1 step 3); a
second device only reads until `lane` exists (step 5); history of groups from the own device and files without being asked.
