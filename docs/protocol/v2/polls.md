# Polls

A poll is a question with 2–10 answers posted in a chat, a group or one of its channels. Everyone who may write there
may vote; votes are open (everyone sees who chose what). No server counts anything: each node tallies from its own log.

## 1. Events

| What | Event | Body |
|---|---|---|
| The poll | `MSG` (kind 1) | `MsgBody.poll = PollDef`; `MsgBody.text` is the question (older readers show it as text) |
| A vote | `poll.vote` (kind 19), `target` = the poll message | `PollVoteBody{choices}`: option indices, ascending, no repeats, each `< 10`; an empty list withdraws the vote |
| Closing | `poll.close` (kind 20), `target` = the poll message | none |

`PollDef{question, options[], multi, closes_at}`. Limits: question 1–300 runes, 2–10 options of 1–100 runes each, options
distinct, `closes_at` ≥ 0 (unix ms, 0 = open until closed). A poll message carries no attachment. A `MSG` whose `PollDef`
breaks a limit is refused like any bad body. Editing the text of a poll message changes nothing shown: the question is the
`PollDef`'s.

## 2. Application

- **Right.** `poll.vote` and `poll.close` need the right to write (`Send`) in the conversation; a reader or a member in a
  timeout is refused (`ErrForbidden`, kept without effect like any refused event). Announcements channels do not stop a vote.
- **A stub is fine.** A vote may arrive before its poll (sync order); it is kept on the message's view and counts once the
  poll is there.
- **Latest vote wins.** Per member the view keeps the vote with the greatest `(lamport, author, seq)` — the same order as
  every other last-writer-wins register of the log. Two votes of one member in any order of arrival give the same result.
- **Close.** Only the author's `poll.close` counts. A vote counts when it is ordered before the close, i.e. the close is
  later than it by that order, and when its own time (`ts_ms`) is before `closes_at`. The poll is shown closed once the
  author closed it or `closes_at` passed by the reader's clock (a display only: which votes count never depends on it).
  The vote's time is the voter's own claim, so a deadline is not proof against a member who back-dates a vote.
- **Validity of a vote** is judged when tallying, against the poll: an index past the options, or several indices on a
  poll with `multi = false`, make the vote count for nothing (it still replaces the member's earlier vote).
- **Delete.** Deleting the poll message removes the poll with it (as for any message).

## 3. Totals

The shown poll is `{question, options[{text, count, by[]}], multi, closesAt, closed, voters, mine}`: `count` and `by` per
option from the counted votes, `voters` the members whose vote counts, `mine` my own counted choice. Nodes that hold the same
events show the same numbers. Anonymous votes are not part of this version.

## Storage of replaced votes, reactions and edits (tombstones)

A member's newer vote on a poll, reaction (per emoji) or edit (per message) replaces their earlier one in the view. The
earlier event stays in the author's chain (its seq, prev and signature do not change), but a node keeps its body no
longer: it is stored and synced as a tombstone, the event without its body and with the body's hash, which the
signature covers (`signedBytes`). A node that holds a tombstone checks the chain and the signature as for any event and
applies nothing from it. Which event is the newer one is decided by the register order (lamport, author, seq), the same
on every node, so a late older event is stored as a tombstone at once, and a full copy that arrives for a stored
tombstone is weighed again like any other. A deleted message loses the bodies of all its edits. One live body per
(author, subject) remains, so a flood of events costs a header each, not a body.
