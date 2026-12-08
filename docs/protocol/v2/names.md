# names/1 — user names on the official servers

`@name → account key`, so that a person can be found without a 64-character key or a link. This is a first, free service run
on official test nodes. It is a **directory**, not an identity: a contact is and stays its account key (the node ID is the hash
of that key); a name is one way to learn the key and a label on it. Blockchain names (`alice.ton`, `alice.t.me`,
[objects.md](objects.md) §8) are another kind of record, added later; the `kind` field is reserved for them.

Status: specification, no code. The service number 9 `names` ([registries.md](registries.md) §3) is taken for it.

## 1. Roles and trust

- **Name server.** A role of an official node. It keeps the records, enforces the rules and signs what it answers with the
  **names key**, an Ed25519 key of its own (not the list key, not a release key, not the node's identity).
- **How a client knows it.** The signed list of entry nodes ([bootstrap-list.md](bootstrap-list.md) §2) carries lines
  `#names v=1 key=<base64url akey> device=<base64url device ID> node=<base64url node ID> role=primary|copy`. They are comments, so builds that do not know
  them skip them. They count only inside a list that passes §2 there (embedded or fetched). At most 4 lines. A build without such
  a line has no names features and shows none.
  The list carries **no card** of the server (a card lives days, and one that ran out would spoil the whole list): the client
  takes a card it holds or finds in the DHT under `node`, and uses it only if it is in its term and of `device`.
- **One writer.** Names are unique, so one server (`role=primary`) accepts claims. A `copy` serves lookups and search from
  records the primary signed and never signs a record itself. While the primary does not answer, registering and every other
  change **wait** (the app keeps the wish and tries again, and says so), and lookups and search go to the copy. A record lives 7
  days (§4), so after that long without the primary the copy has nothing to answer.
  **Later (not built):** the copy pulls from the primary an append-only log of the signed records, numbered by `seq`.
- **Rotation of the names key.** A list names the old and the new key; records are accepted under either; a later list drops
  the old one.

## 2. Names

- 3 to 32 characters of `a`–`z`, `0`–`9`, `_`. Input is lowercased; nothing outside ASCII is accepted or translated.
- Starts with a letter; does not end with `_`; no `__`.
- **Look-alikes.** The *skeleton* of a name removes `_` and replaces `0`→`o`, `1`→`l`, `i`→`l`, `rn`→`m`, `vv`→`w`. Two
  accounts cannot hold names with one skeleton. The skeleton is used only for this rule: lookup is by the exact name.
- **Reserved.** The server keeps a list compared by skeleton: `echofog`, `admin`, `administrator`, `root`, `system`, `support`,
  `help`, `security`, `official`, `moderator`, `team`, `staff`, `abuse`, `info`, `server`, `names`, `null`, and every name whose
  skeleton starts with that of `echofog`. The operator can add to it; a name already held is not taken away by an addition.

## 3. The claim (what the account signs)

A signed object ([objects.md](objects.md) §2), label `echofog/name-claim/1`, signed by the **account key**. Body ≤ 17000 bytes, lifetime ≤ 180 days.

```
message NameClaim {
  uint32 kind     = 1;   // 1 official name; 2 TON DNS, 3 t.me reserved
  string name     = 2;
  uint64 issued   = 3;   // unix seconds; rises with every claim of the account
  bool   findable = 4;
  bool   release  = 5;   // give the name up
  string reach    = 6;   // a contact link (objects.md §10), ≤ 16384; empty unless findable
  bytes  server   = 7;   // device ID of the name server it is made for
}
```

Every change is a new claim: registering, renaming, switching *findable*, refreshing `reach`, renewing, releasing. The server
takes a claim only if the signature verifies, `server` is itself, `issued` is within 10 minutes of its clock and above that of
every claim it has taken from the account, released and removed ones included (§11); a claim that is not findable and has a
`reach` is invalid.

**The same claim again, with the queue of §7.** A claim equal byte for byte to the one waiting in the queue for that account, or
to one taken from the queue that is still the account's newest, is answered (`queued`, or `ok` with the record) without the two
checks on `issued`; this takes nothing anew, so a claim since replaced or released gets `stale`. Any other claim of the account
that passes the checks replaces the waiting one.

Rules:

- **One name per account.** A claim for another name replaces the old one.
- **Renaming** is accepted at most once per 30 days. The old name is then released.
- **Term.** A name is held until `issued + 180 days` of its newest claim. The app renews by itself: at start and once a day, if
  its newest claim is older than 30 days, or `reach` needs refreshing (below).
- **A release** gives up whatever the account holds and whatever it waits for in the queue (§7), whichever valid name it
  says, and is `ok` also when there is neither: the app may not know which of its claims arrived.
- **Release and expiry.** After a release or the end of the term the name is not given to **another** account for 90 days (its
  skeleton too); the former holder can take it back.
- **Who can be findable.** For now only a node without a listener (hidden mode): whoever comes in by the link of any
  other node would be handed its card with its addresses. The app of such a node refuses the switch with
  `names-needs-hidden` and says: «Поиск по имени работает в скрытом режиме: иначе по имени можно узнать адрес
  устройства» / "Search by name works in hidden mode: otherwise a device's address could be learnt from its name".
- **`reach`.** The account key alone does not reach somebody without a public listener, so with `findable` the claim carries a
  contact link. It leads through our relays and rendezvous only and **names no address of its owner**, whatever kind of node
  the owner is:
  - an invitation link as a reach-only node makes it ([drafts/reach-card.md](drafts/reach-card.md) §2, §3): a card of scope
    `invite` with `s`, **without addresses and masking keys**, reached by the rendezvous ID of the invitation at the official
    relays;
  - `i=` with anchors that are relays of the signed list;
  - an optional `n=`, an entry line of the signed list ([bootstrap-list.md](bootstrap-list.md) §5).

  The server refuses (`invalid`) a claim whose card has an address or a masking key or whose anchors are not relays of its
  list; the client checks the same (§8). The invitation admits any number over its life, like the standing contact link
  (reach-card.md §3); its bounds on strangers held at once and per hour are shared by everybody who found the name, so one of
  them can fill them. The app makes an invitation of its own for this use (the standing link is not touched by that) and revokes it when *findable* is
  switched off. Its terms are shorter than the name's, so the app sends a fresh claim before the earliest of them ends (in
  practice every few days while it runs). Publishing an invitation lets anybody who finds the name connect.

## 4. The record (what the server signs)

Label `echofog/name-record/1`, signed by the names key. Body ≤ 18000 bytes.

```
message NameRecord {
  bytes  claim    = 1;   // the NameClaim envelope as received
  uint64 since    = 2;   // when this account first got this name
  uint64 checked  = 3;   // when this record was signed
}
```

Lifetime of the envelope ≤ 7 days. The account's own signature travels inside: a server, or whoever has its key, cannot bind a
name to an account that never claimed it. It can still bind a name to an account of its own (§10).

## 5. Service

`OPEN{service = 9, version = 1}`. Frames ([services.md](services.md) §1 rules apply):

| Type | Frame | Body | Max |
|---|---|---|---|
| 0x40 | HELLO | `{ uint64 req = 1; uint32 purpose = 2; }` 1 claim, 2 search, 3 lookup; one before each request | 16 |
| 0x41 | PUZZLE | `{ uint64 req = 1; bytes challenge = 2; uint32 bits = 3; }` | 64 |
| 0x42 | CLAIM | `{ uint64 req = 1; bytes claim = 2; bytes solution = 3; }` | 18432 |
| 0x43 | RESULT | `{ uint64 req = 1; uint32 status = 2; uint64 retry_at = 3; bytes record = 4; }` | 19456 |
| 0x44 | LOOKUP | `{ uint64 req = 1; string name = 2; bytes solution = 3; }` | 96 |
| 0x45 | RECORD | `{ uint64 req = 1; bytes record = 2; uint32 status = 3; uint64 retry_at = 4; }` status 0 with an empty record: nothing to say | 19456 |
| 0x46 | SEARCH | `{ uint64 req = 1; string prefix = 2; bytes solution = 3; }` | 96 |
| 0x47 | FOUND | `{ uint64 req = 1; repeated string names = 2; bool more = 3; uint32 status = 4; uint64 retry_at = 5; }` ≤ 20 names | 1024 |

`status`: 0 ok, 1 taken (also for a skeleton and the 90 days), 2 reserved, 3 bad-name, 4 too-soon (`retry_at`), 5 puzzle,
6 rate, 7 stale, 8 invalid, 9 queued (§7). RECORD and FOUND use 0, 5 and 6. Timeout 10 s per request.

An answer that is not status 0 says **nothing about the name**: the app says that the server is busy and when to try again,
never "not found", and changes nothing of what it keeps about a contact. A server that cannot read or write its store
answers `rate`: a record it cannot read is never taken for a free name, and a change it cannot keep whole is not made.

**LOOKUP** answers a record only for a name whose holder is findable: with the switch off a person is not found by the
exact name either. A name that is not held, one held by somebody not
findable and a released one give the same empty answer. (Whether a name is free is learnt only by claiming it, at the price of
a puzzle.)

**SEARCH** takes a prefix of 3 characters or more and answers names only, findable holders only, in alphabetic order, at most
20, with `more` when there are others. There is no paging: a longer prefix narrows. The app then looks the chosen name up.

## 6. How a client talks to the server

- **Through a relay only**, whatever the user's route setting: the principle of "relay only" (`relay-required`) applies to every
  names request. The relay is not the name server's node. With no such relay there is no request and the app says why.
- **With a throwaway identity** ([handshake.md](handshake.md) §4): a fresh account, device and handshake key and a minimal card
  for each session, never reused. The server's card is known (the list names its device ID), so the server is authenticated; the
  client is not. Nothing of the user's account is in a LOOKUP or SEARCH. A CLAIM names the account because that is what it is
  about; it is sent in a session of its own, never in one that has looked anything up.
- The name server registers on the official relays so that it can be reached this way.
- **One request, one identity.** A session carries one HELLO and one request (a claim, a lookup or a search) and is closed;
  the next request is made under another throwaway identity, so two requests are not tied together by who sent them.

## 7. Against grabbing and enumeration

The server sees no client address (§6), so limits by address do not exist. What holds instead:

- **Puzzle.** Every CLAIM, LOOKUP and SEARCH is preceded by its own HELLO, whose challenge is bound to the session, valid 2
  minutes and used once. The solution is a nonce with
  `SHA-256("echofog/names1/puzzle" ‖ challenge ‖ H(request) ‖ nonce)` starting with `bits` zero bits; `H(request)` is the hash of
  the claim, the name or the prefix. Defaults: 22 bits for a new name or a rename, 12 for any other claim, 16 for a search, 14
  for a lookup; the server raises them under load, never above 26. A client refuses a puzzle above 26.
- **Per session:** one request (§6).
- **Registrations get dearer with their rate.** For a new name or a rename `bits` follows the new names of the last hour: up
  to 100, 22; over 100, 23; over 200, 24; over 400, 25; over 800, 26.
- **An emergency bound, with a queue.** Over 1000 new names in the last hour a claim that passed every check is not refused but
  **queued**: `queued` with `retry_at`, and the name is held for that account in the order of arrival. Sending the same claim
  again answers `queued` or, once it is taken, `ok` with the record. The queue holds at most 10000 claims, each for at most 24
  hours; only when it is full is the answer `rate`.
- **Lookups and searches** have a global bound per second; over it, `rate` with `retry_at`. **Renewals** (a claim for the name
  the account holds) are bounded for each account apart, 10 in an hour, with the same answer: they are cheap and each writes a claim, and
  nobody else's renewals hold an account up. A claim that turns *findable* off is outside the bound.
- **Per relay:** the relay's own limits on circuits to one target apply.
- Reserved names, look-alikes, one name per account and the 30 and 90 days (§2, §3). Accounts are free, so none of this stops a
  determined squatter, so the operator has commands on the server: `echofog-node v2 names remove NAME` takes a name away
  (the lookup answer is then the empty one, nobody gets the name for 90 days, the former holder included, and the server keeps a
  signed removal record), and `names reserve NAME` / `names unreserve NAME` add to the reserved list and take from it.
- **What stays open.** 26 bits are seconds of one computer, so a determined person can still keep registrations dear and the
  queue busy. Names already held, lookups and renewals are not touched by that.

## 8. The client's checks and pinning

A record is used only if all hold: its signature is by a names key of the list in force; it is within its term; the claim inside
verifies under the account key it names, is of kind 1, is for the name asked, names the primary server of the list and says
findable and not release; `reach`, if present, passes every check of a contact link, its card belongs to that account and has
no address and no masking key, and its anchors are relays of the list. Anything else is "not found", logged without the name.

The client remembers, for every name it has accepted a record of, the highest `issued` of the claim inside, and does not take
an older one (a replay, or a copy that lags behind): it is as if the server had not answered.

**A node named by another's link needs consent.** As with every link ([bootstrap-list.md](bootstrap-list.md) §5 and the
"relay only" rule), a node that only `reach` names (its `n=`) is not dialed until the searcher agrees: the app says
`entry-needs-consent` and asks («Подключиться» / «Отмена»), and remembers the answer for that node. The searcher's own entries
and the signed list need no question.

- **Adding** a contact from a record pins the **account key**, as from any link. The app keeps beside it: the name, the server's
  key, `checked`.
- **The mark.** The contact card says «Имя подтверждено сервером EchoFog, {дата}» / "Name confirmed by the EchoFog server,
  {date}" with `@name`, the date of the last record that named the same account. It goes when a later check says otherwise, not
  when a check could not be made. This is not the safety-code mark: «Проверено» is set only by the user comparing codes.
- **Checking again is the user's choice.** By default the app looks a contact's name up only when the user presses «Проверить
  имя» / "Check the name" on the card. A switch «Проверять имена контактов раз в неделю» / "Check contacts' names weekly",
  **off by default**, makes it check each once a week at random times; beside it the app says what the servers can see (§10).
  A key that changes under a name does not move the contact whether or not it is noticed: that is what pinning is for.
- **A name that moves.** If such a check finds that a name now leads to **another** account, nothing is replaced: the contact keeps
  its key and its history, loses the name mark and gets a local line «Имя @name теперь ведёт на другой ключ. Это может быть
  другой человек» / "@name now leads to a different key. It may be someone else". Adding the new key warns the same way, and
  says so when the old contact had a verified safety code. Nothing is ever written to by name: messages go to the pinned key.
- A name that becomes unfindable or is released just loses the mark.

## 9. In the app

- Registration states what it publishes and asks a choice with no preselection for it to be on: «Меня можно найти по имени» /
  "People can find me by name". **Off by default.** Off: no `reach` is sent, the server drops the one it had, LOOKUP and SEARCH
  answer nothing.
- While the primary server does not answer, registration says «Сервер регистрации сейчас недоступен. Изменение будет
  отправлено, когда он ответит» / "The registration server is not answering. The change will be sent when it does".
- Search: an exact `@name` is looked up as typed; a prefix of 3 or more characters is searched. Requests go out when the user
  confirms the search, not on each key press.
- Settings: the name, the switch, when it was renewed, rename (with the date from which it is allowed), release.

## 10. Threat model

| Who | Can | Cannot | Held by |
|---|---|---|---|
| A name server (or a thief of the names key) | give another key for a name to somebody who has not pinned it; hide, refuse or remove names; see every claim, lookup and search text | read messages; change a pinned contact; bind a name to a victim's key the victim never claimed | pinning, the warning of §8, the safety code |
| The relay | see that an address talks to the name server, when and how much | read the requests | end-to-end session |
| Relay and name server of **one operator** | match a request to an address by time and size: a claim ties the account and its name to the address it was sent from; checks of contacts' names show which names an address asks about, over time **its list of acquaintances** | see it from the content of a request alone | stated to the user; checks of contacts are off unless asked for (§8), each under an identity of its own; volunteers' relays are preferred when there are any |
| A stranger | collect the findable names slowly, and their contact links (which name no address of the owner); write to those people | see people who did not switch *findable* on, or learn that they exist, short of paying a puzzle per claim attempt | off by default, §7; the user's contact-request controls |
| A squatter | take names nobody holds, one per account, at a puzzle each | take a held name, a reserved one, a look-alike | §2, §7 |
| An impostor | register a name that resembles a person's | have one with the same skeleton | §2; the safety code |

What the user is told at registration: the server keeps the name and the account key; with the switch on it also keeps the
contact link and shows it to whoever asks for the name; the name server and the relays are run by the project, which could by
timing connect the name with the address it was registered from, and learn which names are looked up from there, contacts'
names included if they are checked; releasing removes the record but cannot take back what others have already seen.

## 11. Storage on the server

By skeleton: the newest claim, `since`, and for a released or expired name the former account and the date it becomes free.
By account: the highest `issued` taken, kept for good, also after a release or a removal by the operator. A claim is readable
inside every record, so without this anybody could bring a released name back within the 10 minutes of §3.
For a name the operator removed: `name-removal/1`, `{ string name = 1; uint64 removed = 2; }` signed with the names key, 90
days; it is not sent to clients (it is for the log of the copy, §1). Also the names the operator reserved.
No addresses, no request log with names or prefixes. A claim that replaces one with a `reach` removes it with the old claim.
