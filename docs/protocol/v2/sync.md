# sync/1 — what the devices of one account tell each other

One account key is on every device (variant A, [link.md](link.md)). The devices of an account write to each other with
chat/2: a letter from the account to itself, **sealed for one device** (its own ratchet session), one letter per other device
of the signed list `devices/2` ([objects.md](objects.md) §6), at most 3 of them.

- **Way: the channel of the own devices.** Over an open session with that device, otherwise into the queue its card names
  ([link.md](link.md), "Cards"). Never the account's mailbox: the first device that fetched it would take what another one is
  meant to open. Never the directory: the letter is sealed with the prekeys of the card. A letter the queue took is done: no
  delivery receipt is sent between own devices. A device that gave no card is not looked for (the sender notes
  `no-own-device-card`); the letter rests until a card comes or its term ends.
- **First letter.** It carries the sender's introduction as any first letter does; of it only the prekeys are used, against
  the receiver's own list. It does not become an address of the account.
- **Heard** only from a device of the account's own list, other than this one. A letter of this kind from anybody else, or from
  the own account without a listed device, is dropped. It is a wire (it has `metadata`): never shown as a message, never counted
  as a talk with anybody.

## Cards and lists

`metadata = "fogd1|" ‖ base64(device card)` and `metadata = "fogd1list|" ‖ base64(devices/2)`; term 30 days. See
[link.md](link.md). They are taken by the node and never reach the application.

## Contacts

What a device knows of a contact goes to the other devices of the account: a hidden contact is in no directory, so a linked
device has no other way to write to it. `metadata = "fogd1contact|" ‖ JSON`, at most 28 KiB, term 30 days; byte strings are
base64.

| field | content |
|---|---|
| `a` | node ID of the contact (32 bytes) |
| `l` | the contact's `devices/2` |
| `i` | the contact's introduction as it is kept (`Intro`, [services.md](services.md) §4.2.1): prekeys, mail anchors, queues, meeting secret |
| `c` | cards of the contact's devices, at most 8 |
| `p` | passes the contact gave, at most 8: `d` device ID, `s` secret (16 bytes), `t` end (unix seconds), `h` others hold it too |

In the outbox the records have room of their own, and copies of what came in take the room of catch-up: neither shuts
out a copy of what was written on this device.

A record that does not fit goes without `l` (when `i` is there), then with fewer cards.

- **Sent** for the contacts the user keeps, never for strangers or blocked accounts: all of them to a device that has just
  been linked (once its card is there), then a record that changed (the term of a pass counts by the day).
- **Taken** from a listed device only. Lists, cards and the introduction are checked against `a` as if they had come from
  the contact. A pass replaces the one kept for the device only when it lasts longer, or replaces a shared one with one that
  is not; its term is bound as that of `PASS_GRANT`. What came this way is not sent on.
- **A pass is a bearer secret:** it travels in this channel only (sealed for one device) and is never logged.
- **Removal:** a removed device is sent nothing more and keeps what it had. The contact refuses it by its identity
  (`device-revoked`), not by the pass.

## Copy of a message of a direct chat

`metadata = "fogself1:" ‖ hex(node ID of the contact) [‖ "|" ‖ base64(the contact's devices/2)]`, `conv_event` = the event of the direct chat exactly as it was sent to
the contact (message, edit, delete, reaction). A contact writes to one device of the account, so the device that takes an
event from a contact sends it to the others the same way (not a message request, nothing of a blocked account); what came
as a copy is not sent on, and the log shows an event once however many ways it came. The receiving device takes it into its log of the chat of the account with that
contact; the log checks the signature and the chat id, so a copy can bring nothing the chat could not. Groups are not copied.
Term: 24 hours.

A device takes at most 200 copies at once and 20 a second after that. A copy over that is neither acknowledged nor
dropped: it waits and is taken later.

The list is there when the sender knows it: it names the contact's key, and a linked device may have no other way to it
(a contact that is in no directory). The receiving node keeps it by its signature, only if it is the list of the node named,
and takes it off the wire before the application sees the copy.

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
