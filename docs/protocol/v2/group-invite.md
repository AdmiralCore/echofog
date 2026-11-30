# Group invitation links and the join message

Status: describes what protocol 2 does today (application layer). It adds no frame, service or registry
number. Both formats are compatibility surfaces between clients: a change needs a new link prefix or a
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

## 2. The join message `fogjoin2:` (v1)

A newcomer who holds a link asks to be let in with one chat/2 personal message
([services.md](services.md), `chat/2`), end to end like every other. Its `metadata` field is

```
"fogjoin2:" || {"v":1,"g":"<group_id>","n":"<nonce>","p":"<64 hex: the newcomer's account key>"}
```

at most 2048 bytes. It is not shown as a chat message.

**To whom.** To the maker of the invitation (`i`). For a link with approval (`a`) also to the creator of
the group (`genesis.creator_pub`) when that is another account: either may be the one who can decide.
The nonce of a link without approval lets in whoever holds it, and the creator may have left the group
or been removed since, so such a message goes to the maker alone.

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

A hidden node publishes no records ([dht.md](dht.md) section 7), so a newcomer who does not know it
cannot reach it with a join message.
