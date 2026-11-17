# Telephone: a drawing and word chain game in a chat

Status: **application-layer format, version 1** (MSG-FUN-3). This document defines the optional
game "broken telephone" (Russian: «испорченный телефон») played in a chat: a word, a drawing of that
word, a word for that drawing, a drawing of that word, and so on. It is not a wire-protocol layer.
Every move is an ordinary chat message whose `metadata` string (`convlog.MsgBody` field 3, see
[doodles.md](doodles.md) §1) carries a `phone` member. Nothing new is sent on the wire, and no server
stores or inspects a game.

The drawing of a move is the stroke format of [doodles.md](doodles.md), unchanged and validated with
the same limits (§7 there). The key words MUST, MUST NOT, SHOULD, MAY and OPTIONAL are used as in
RFC 2119 and RFC 8174.

## 1. Where a game lives

A game is one **start message** and the **moves** that answer it. The id of the start message (32
lowercase hex characters) is the game id, `g`. Moves are sent as comments in a **thread** under the
start message (`Thread` = `g`), so the chat timeline shows one card per game and not one line per
move. A game with one more start is another game.

The metadata of every game message is a JSON object with a `phone` member. Other top-level members
are reserved and MUST be ignored (as in doodles.md §1; the tone of a text is such a member). A
message has either `phone` or `doodle`, not both: a message with both is read as a drawing, and its
`phone` is ignored.

`text` is REQUIRED and non-empty: it is the plain fallback. A client that does not know `phone`, or
cannot parse it, MUST show `text` as an ordinary message, without an error and without dropping it.
A client SHOULD send "Игра: испорченный телефон" (or the language of the sender's interface) as the
text of a start, and "Ход в игре «испорченный телефон»" as the text of a move. The text of a move
MUST NOT contain the word or the drawing: the game hides the previous item from the players (§8).

## 2. The start

```json
{"phone":{"v":1,"k":"start","players":["<node id>","<node id>","<node id>"],"word":"кот в сапогах"}}
```

| Field | Meaning |
|---|---|
| `v` | `1`, the only version |
| `k` | `start` |
| `players` | 3 to 8 distinct node ids, 64 lowercase hex characters each, **in the order of play** |
| `word` | the first word or phrase, 1 to 40 characters, no control characters |

The sender of the start MUST be `players[0]`. `players[0]` has already played: the word is its move.
The turns are `1 … len(players)−1`, and turn `n` belongs to `players[n]`. A start that breaks any
rule of this section is not a game: the message is shown as text.

## 3. A move

```json
{"phone":{"v":1,"k":"draw","g":"<start id>","n":1,"prev":"<id>","d":{"v":1,"layer":0,"strokes":[...]}}}
{"phone":{"v":1,"k":"word","g":"<start id>","n":2,"prev":"<id>","w":"гусь в шляпе"}}
{"phone":{"v":1,"k":"skip","g":"<start id>","n":3,"prev":"<id>"}}
{"phone":{"v":1,"k":"leave","g":"<start id>"}}
```

| Field | Meaning |
|---|---|
| `k` | `draw`, `word`, `skip` or `leave` |
| `g` | the game id |
| `n` | the turn this entry plays, `1 … len(players)−1` (not for `leave`) |
| `prev` | the id of the entry this one builds on: the last counted entry before it in the chain the sender saw (a move or a skip), the start when there is none. Not for `leave` |
| `d` | for `draw`: one doodle layer, `layer` 0, no `base`, no `ref` (§7 of doodles.md applies in full: at most 64 strokes, 512 points per stroke, 2048 per layer, 4096 bytes of metadata) |
| `w` | for `word`: 1 to 40 characters, no control characters |

- `draw` is a move when the item before it is a word; `word` is a move when the item before it is a
  drawing. A word may follow only a drawing and a drawing only a word; the first move after the start
  is therefore always a drawing. A `skip` takes no item, so the kind of the next move follows the last
  item that exists (§5).
- `skip` has two senders. The player of the turn may **pass** at any time. Any other player of the
  game may **skip** the turn once it has overrun (§6).
- `leave` is sent by a player who quits. From then on every turn of that player is passed, in the
  order of the game, without any further message. The starter MAY leave too; the word it gave stays.

An entry that breaks its rules (§4) is **not a move**: the receiver does not count it. It is shown
nowhere as a move; the thread keeps it like any message.

## 4. What the receiver checks

The **receiver is the judge**. The sender's interface, its clock and its promise to follow the rules
decide nothing; a modified client can send anything and every receiver resolves the same state from
the messages. For one game the receiver reads the start and the entries of its thread and counts an
entry only when all of this holds:

1. the entry's author is the player of turn `n` (`players[n]`); for `skip` that author, or any other
   player of the game when §6 allows it; for `leave` any player of the game;
2. `g` is the start the entry is in the thread of; the version is 1; the keys of its kind and no
   others are present (a `d` in a `word`, or a `w` in a `draw`, makes the entry void);
3. `n` is in `1 … len(players)−1` and `prev` names the last counted entry before turn `n` in the
   chain (the start when there is none; a turn passed because its player left adds no entry);
4. the kind matches the last item of the chain it builds on (§3), and the payload is valid: a drawing
   passes `ValidateDoodle`, a word passes §3.

**Turn out of order**, a move of a turn that is not yet reached or already decided, an entry of a
stranger, a repeat and a drawing over the limits are all dropped by these rules; none of them
changes the game.

**Games per chat.** The games of a chat are taken in the order of their start ids (ascending). A
start counts as a game only if, before it, this chat has fewer than 3 unfinished games and its
sender has no unfinished game. A start that does not count is shown as text. The receiver reads at
most 64 entries of one game, at most 16 of one author, the smallest ids first, so a fast sender does
not make a game grow without bound.

## 5. One result for any order of arrival

The state of a game is a function of the **set** of its messages (and, for §6, of the local time):
it does not depend on the order in which they arrive, and two clients that hold the same messages
show the same game.

1. The chain starts at the start.
2. Turn `n` (`n = 1 …`) has candidates: the valid entries of §4 whose `prev` is the last entry
   reached. A turn of a player who left is passed, as a candidate that any move of that player beats.
3. If several candidates exist (a repeat, a move and a skip that crossed) the chain follows **the
   longest chain**: the candidate that leads to the most counted turns after it. Among equal chains a
   move wins over a skip, and among equals the smaller entry id (the lowercase hex string, byte-wise)
   wins. The same rule picks the winner when one author sent two entries for a turn.
4. A turn is **resolved** when it has a chosen candidate or is passed. The game is **over** when all
   turns `1 … len(players)−1` are resolved.

A late move that arrives after a skip of its turn, and after the turns behind it, loses to the
longer chain: it is kept in the thread and never counted. A late move that arrives before anyone
built on the skip wins over the skip, because a move beats a skip when the chains are equal.

## 6. Time of a turn

A turn has a limit: **120 seconds** for a drawing and **45 seconds** for a word, plus **10 seconds**
of tolerance for the path of the messages. The limit starts when the **receiver** received the
entry the turn builds on (the start for the first turn); the sender's clock is not used anywhere in
this document. When a game is opened after a restart, the entries that were not seen by this client
are taken as received at the moment it first read them.

- A skip by the player of the turn (a pass) counts at once.
- A skip by another player counts only when the receiver has waited the limit and the tolerance. A
  skip that came earlier is **held**: it is not counted until then, and after that it counts without
  being sent again.
- A client MAY send the skip itself when its timer has run out: the starter at the limit and the
  tolerance, the other players ten seconds later. Several skips of one turn are one skip (§5).

The limit is the same for every game and is not a setting of the sender.

## 7. The result

When the game is over, the **chain** is the start word and then the counted items in order: the
author, the kind and the payload of each, and a gap for each turn that was passed or skipped. A
client shows the chain as a slideshow: a card for each item, one after the other, and the author's
name next to it. With the system's reduced motion on (`prefers-reduced-motion: reduce`) or the client's
own switch (doodles.md §8), the slideshow does not move by itself: the items are shown one under the
other, or one at a time with a button. A drawing may be shown as it was drawn (doodles.md §8) and
nothing more; the pause between items is at least 1 second, and nothing flashes more than three
times a second.

A client MAY save the result as a picture strip (PNG) or a GIF. It uses the export of the recording
that the application already has; it adds no new library for this. The saved file holds drawings and
words only: no ids, addresses or keys.

## 8. What stays hidden, and what does not

The game is among the people of one chat and is a game, not a secret. The message of a move is a
normal message of the thread, readable by everybody in the chat who looks at the log. The interface
hides the chain from the players while it is going on (a player sees only the item they must play
on, and the author of it) and shows it to everybody when the game is over. This hiding is **not
cryptographic** and is said so in the text of the game card.

## 9. Old clients and what is stored

- An older client shows the start as the line "Игра: испорченный телефон" and the moves as ordinary
  messages in the thread; it cannot play and does not break.
- The game is part of the chat journal like any message. No other record and no other key is added;
  nothing here goes into a call, the call channel or the file store.
- The messages of a game are small (a drawing of at most 4096 bytes), so no limit of a chat is
  changed.

## 10. Limits in one place

| Limit | Value |
|---|---|
| players | 3 … 8 |
| word | 1 … 40 characters |
| drawing | the limits of doodles.md §7, 4096 bytes of metadata |
| unfinished games in a chat | 3, and 1 per starter |
| entries read per game / per author | 64 / 16 |
| limit of a turn | 120 s drawing, 45 s word, plus 10 s |
| pause between slides | at least 1 s |

## 11. Not in this version

- Joining after the start, and a game of players who are not in the chat.
- A secret that is kept from the other players of the chat by cryptography.
- A different number of rounds (each player plays once).
- Fetching a drawing by `ref` (doodles.md §6): a move that has one is void.
