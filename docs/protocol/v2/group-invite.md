# Group invitation links and the join message

Status: describes what protocol 2 does today (application layer). It adds no frame, service or registry
number. All formats are compatibility surfaces between clients: a change needs a new link prefix or a
new `v`.

## 1. The link `echofog-group:2:`

```
"echofog-group:2:" || base64url-without-padding(JSON)
```

The whole link is at most 4096 bytes. The web form is `https://<join host>/join/#group/<data>`; the
data is in the fragment, so the page's server does not receive it.

```json
{ "g": { …genesis… }, "n": "<32 hex>", "e": 1730000000, "a": true, "i": "<64 hex>", "s": "<base64>" }
```

| field | meaning |
|---|---|
| `g` | the genesis manifest of the group (below) |
| `n` | the nonce of the invitation, 16 random bytes as 32 hex characters; the group's log names the invitation by it |
| `e` | the end of the term, unix seconds |
| `a` | approval: the maker asks for a decision before anybody is let in; omitted when false |
| `i` | the Ed25519 account key of the maker, hex |
| `s` | the maker's Ed25519 signature (standard base64) over the digest below |

The digest the maker signs:

```
"echofog/v2/group-invite\x00" || genesis hash (32) || n (the 32 characters) || e (uint64, big endian)
  || approval (1 byte, 0 or 1) || i (the 64 characters)
```

The link holds no address, card or pass. Whoever holds it reads the title, the description and the
creator's key.

### 1.1 The genesis manifest

`group_id`, `title`, `description`, `type` (1 private group, 2 channel, 3 open room), `creator`
(hex, SHA-256 of `creator_pub`), `creator_pub`, `created_at` (unix milliseconds), `salt` (16 bytes) and
`signature`. The byte fields `creator_pub`, `salt` and `signature` are JSON arrays of numbers.

The creator signs (Ed25519) the genesis hash:

```
SHA-256(group_id || title || type (1 byte) || creator (32) || creator_pub (32)
        || created_at (uint64, big endian) || salt (16))
```

`description` is **not** in the hash, and the invitation digest covers the genesis only through the
hash, so neither signature protects the description. The hash has no length prefixes between the two
strings `group_id` and `title`.

### 1.2 Reading

A reader refuses a link whose length or prefix is wrong, whose JSON does not parse, whose genesis does
not verify (title and group ID present, known type, signature, `creator` matching `creator_pub`), whose
nonce is not 32 characters, or whose signature by `i` does not verify. Every such failure, and a term
that is over, gives one and the same refusal.

The signatures only show that the signed fields were not changed on the way. Whether the link lets
anybody in is decided by the group's log and by those who read the join message. The log's invitation
event carries the term, the number of uses, the role, the approval flag and the revocation. When it
counts a member's own join, the log checks the revocation, the uses and the approval flag; it does not
check the term. The term is checked by the newcomer when it reads the link, and by whoever receives a
join message. In a private group the log counts a member's own join only with an invitation that does
not ask for approval. In an open room and in a channel a member's own join needs no invitation, so
approval is no border there. The app makes an approval link only in a private group and only for a
member who may manage roles; this is a rule of the app, the log lets anybody who may invite make one.

### 1.3 The link `echofog-group:3:`

A maker without a listener (and a maker who names deciders) writes `echofog-group:3:` followed by
base64url-without-padding JSON of the same fields as `:2` plus:

| field | meaning |
|---|---|
| `d` | at most 4 account keys (hex) of others who may let a newcomer in, chosen by the maker; omitted by default |
| `c` | the way to the maker, `{ "card": …, "s": … }`: an invitation card of the maker's device (standard base64), without addresses, at most 1024 bytes, and the 16-byte access secret of it (standard base64); omitted by a maker with a listener |

At least one of `d` and `c` is present. The maker signs

```
"echofog/v2/group-invite3\x00" || everything the :2 digest signs after its label
  || count of d (1 byte) || d keys (64 characters each)
  || 0, or 1 || length of card (uint32, big endian) || card || s (16)
```

A reader takes `d` and `c` from a `:3` link only; those of a `:2` link are ignored. An older reader
refuses the new prefix. When the link does not fit 4096 bytes, `d` is dropped first; a link that still
does not fit is not made. Before anything is sent, a reader that joins verifies `c`: the card is a valid
invitation card of the maker's account (`i`), carries no address and names the pass of `s`. It then
reaches the maker through an entry node by the rendezvous ID of `s`; `s` is held by everybody the link
reached, so it is dialed with `CONNECT.expect` through a relay that offers `bound-rendezvous` only. In
the web form the data of a `:3` link follows `#group/` with the mark `v3_` (the data of a `:2` link
always begins with `eyJ`). Revoking the invitation also revokes the maker's access pass behind `s`.

### 1.4 Admission queues (`q`)

A hidden node, and often a node without a listener, cannot be found by the directory. A link therefore
names the ways to those who may let a newcomer in, as pointers to introductions (objects.md §10.4).

**Admission queue.** A member who may let in (the creator, and who may manage roles) opens a link queue
of its own for the group (public: a deposit asks proof of work) and keeps the introduction of that queue
(the bytes of `i`, objects.md §10.1; no card, so a node without a public card has one too) on a mail
anchor of the signed list as the full link of a short link is kept (§10.4: kept queue by a token,
14 days, a new token after 7). The introduction is made again at most every 3 days or when the queue
changes. It writes the pointer into its reach record of the group's log:

```
ReachBody.admit = 8   AdmitPointer { bytes anchor = 1 (32); bytes token = 2 (16); bytes sum = 3 (8) }
```

It writes a new record when the pointer changes, and closes the queue when it loses the right or leaves.
`admit` is not counted in the 1152-byte bound of a record.
A reader ignores the pointer of a member that may not let in.

**In the link.** `:3` gets one more field (`a` is taken by approval):

| field | meaning |
|---|---|
| `q` | at most 2 entries `{ "k": <account key, hex>, "p": base64url(anchor ‖ token), "h": base64url(sum) }` |

The maker copies the pointers its log holds: the creator's first, then one other member who may let in
(not the maker itself). When `q` is not empty the signed digest of §1.3 goes on with
`count (1 byte) || per entry: k (64 characters) || anchor (32) || token (16) || sum (8)`; without `q`
it is as before. A link longer than 4096 bytes loses the second entry first, then `d`, then the first.

**Newcomer.** For each entry it fetches the introduction (§10.4, "Reading"; it must be of account `k`),
takes it as that of a link it opens, and sends the join message of §2 to `k` as to the maker.
An entry that cannot be fetched is tried again with the repeats of §2. A refusal (§2) of a link without approval counts from the maker only; of a link with approval from the
creator and from `k` too.

**What the anchor sees.** An anchor of `q` never learns the newcomer's node ID. The newcomer reads the
pointer and deposits the join message under a one-time identity, as a hidden node: it reaches the
anchor through a relay and takes part in no hole punching. It uses an anchor only when the signed
anchor list (handshake.md) names it; an entry with another anchor is passed over. Letters into the queue go to its anchor alone: nothing else the introduction names is dialed. The account of the
newcomer is inside the sealed letter, for the admitter alone: `p` of §2 is checked against it.

**Admitter.** A join message that came through the admission queue is read as any other (§2), from a
stranger too; the answer and the history go to the sender by the introduction its letter carried.

A pointer opens for at least 7 days after the link was made; later the newcomer has only the maker and
the directory. Whoever holds the link learns the anchor of those named in `q` and can put join messages
into their queue, at the price of the proof of work; revoking the invitation does not close the queue.

## 2. The join message `fogjoin2:` (v1)

A newcomer who holds a link asks to be let in with one chat/2 personal message
([services.md](services.md), `chat/2`), end to end like every other. Its `metadata` field is

```
"fogjoin2:" || {"v":1,"g":"<group_id>","n":"<nonce>","p":"<64 hex: the newcomer's account key>"}
```

at most 2048 bytes. It is not shown as a chat message.

**To whom.** To every account the link names: the maker of the invitation (`i`), the creator of the
group (`genesis.creator_pub`) and the account `k` of every entry of `q` (section 1.4), one copy each. Whichever of them is there answers; the
invitation is an event of the group's log, so any member can check it. A creator who has left the group
or was removed since learns the nonce this way; it does not answer, and a ban or the revocation of the
link keeps it out. A link names nobody else: while all of them are away the newcomer waits, and when no
copy has arrived after 8 s the node says that nobody who may let it in is there.

**When.** At once when the newcomer joins. The one exception is a node that holds the history and the
invitation already (it was in the group before) and joins by a link without approval: it writes its join
event directly. While the group waits, the message goes again at the start of the node and every 30
minutes ±20 %, until the earlier of seven days after joining and the end of the link's term. The person
may ask again by hand, at most once a minute per group. While the last copy to an account still waits in
the chat/2 outbox (which repeats its delivery by itself), no other copy is queued for that account.
Past that deadline nothing is sent and the node shows the wait as expired; the group stays listed so for
seven more days and is then removed, unless the person removes it sooner. A node that was let in by an
invitation once, whether by its own join event or by another's, neither repeats the message nor writes a
join by that invitation again, so a removed member does not come back by itself.

**The receiver** drops it without an answer unless all of this holds: `v` is 1; `p` is the account the
message was authenticated from; the receiver keeps the group, is a member of it and the group is not
closed; `n` names an invitation of its log that is not revoked, not used up and not past its term; `p`
is not banned.
A blocked contact is dropped too. Then:

- `p` is already a member (a device that lost its copy): the history is handed over;
- the invitation asks for approval: a request is kept, only by a member who may manage roles. At most
  20 requests wait per invitation and 200 per group, for seven days. A request is kept by each of the
  receivers that may manage roles, and each decides for itself. A node that declined a request does not
  keep it again for the same invitation for seven days from the decline; the other holder of it is not
  told. A request goes when the log says that its account joined, was removed or was banned. A declined
  newcomer is told nothing;
- otherwise the history is handed over.

**Handing over** sends the events of the group's log (at most 1 MiB; the sync brings the rest) and
starts a sync. It goes to one account at most once in 10 minutes, and a group hands over at most 10
times a minute on the word of join messages.

**Admission.** Without approval the newcomer, once the history and the invitation are there, writes its
own join event naming the invitation (`via`), and the members weigh it. With approval the member who
accepts writes the join event for the newcomer and hands the history over.

**Refusal of an admission.** The one answer to a join message that is not a hand-over: a receiver for
which everything above holds except that `p` is banned sends `p` one chat/2 message,
`"fogjoinno2:" || {"v":1,"g":"<group_id>","n":"<nonce>"}`, at most 2048 bytes, once in 10 minutes for one
group and key (the table is bounded). It names no ban, no moderator and no reason; the sender is
authenticated by chat/2 like every message. The newcomer takes it only from the maker of the invitation it
holds and, when the link asks for approval, also from the creator or from `k` of an entry of `q`; for the
invitation it holds, and while it is not in the group; then it stops repeating the join message and shows the wait as refused, until the person removes
the line. Any other message of that prefix is dropped without an answer. A request that waits for approval,
or is dropped for any other reason, still gets no answer (AD20); that a banned key learns of its ban is
accepted.

A hidden node publishes no records ([dht.md](dht.md) section 7): a newcomer who does not know it reaches
it only by what the link carries, the way to the maker (`c`, section 1.3) or an admission queue (`q`,
section 1.4).
