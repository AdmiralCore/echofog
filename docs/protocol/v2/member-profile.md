# Member profile in a group (conversation log kind 16)

A member's name and avatar are known to the others only by their key today: a group's member list shows
a short key for everybody who did not add them as a contact. This record lets every member publish their
own name and a small picture inside the group log, so the list shows who is who. A member may also allow
the others of the spaces they are in to add them to their contacts, without the manual approval of a
contact request.

It is application-level data: it travels inside the group log, so only members see it, and no frame,
service or card changes.

## 1. The record

`Event.kind = 16` (**member profile**), `Event.body`:

```
message MemberProfileBody {
  string name = 1;          // 1 to 64 characters, the rules of group-meta.md §2
  bytes avatar = 2;         // optional: a picture of at most 16 KiB (JPEG or WebP, about 96 x 96)
  ContactPermit permit = 3; // optional: see §4; absent when the setting is off
}

message ContactPermit {
  bytes key = 1;            // the key a contact request must come from (the identity key used for contacts)
  string group = 2;         // the space the permit is for (the group id)
  int64 until = 3;          // unix seconds: the permit ends here; at most 7 days after the record's clock
}
```

- The record is the **whole** value: it replaces the name, the avatar and the permit. An absent `avatar`
  means none; an absent `permit` means no permit.
- The event is signed by its author like every event of the log. **Only the author writes its own
  profile**: the record names no other member, and a record whose author is not the member it describes
  (there is no other subject) cannot exist.
- Fields a build does not know are ignored; they stay in the stored event.
- `target`, `reply_to`, `thread` and a channel in `ext` have no meaning and are ignored.
- The body is at most **20 KiB** encoded. A record above that is refused and kept as refused.

## 2. Limits

Every receiver checks them again; a record that breaks one has no effect.

| What | Limit |
|---|---|
| body | at most 20 KiB |
| `name` | as group meta (group-meta.md §2): 1 to 64 characters; valid UTF-8; not only white space; no white space at either end; no control character; no bidirectional override, embedding or isolate |
| `avatar` | at most 16 KiB; JPEG (magic `FF D8 FF`) or WebP (`RIFF....WEBP`); anything else is refused |
| frequency | at most **one profile record per author per 10 minutes** in the log order; a record that comes sooner is refused on receipt and kept as refused (it still counts in the version vector); at most **1000 records per author** in a group |

The rules do not depend on the receiver's time, settings or language, except for the frequency, which is
judged on the record's own clock (the same verdict for every receiver that has the same records).

## 3. Who may write it

- Only in a group, never in a direct chat.
- The author must be a **member** of the group at the place of the record in the log. A removed or banned
  member's records after the removal have no effect (the general rules of the log hold).
- No permission is needed: every member may describe itself. A channel's overrides do not apply.

## 4. The contact permit

A permit lets the members of one space add the author as a contact **without** manual approval. It is
given only when the author turns the setting on: `settings.spaces.allowContactFromSpaces`, off by default.

- The permit is inside the author's own signed record: its signature is the record's. Nobody outside the
  space can see it (the log is held by the members only).
- The key is the identity key the author uses for contacts; the permit is valid only for a contact request
  coming from that key.
- **Validity.** A permit is valid when the receiver's clock is before `until`, the group is the one the
  request is for, and `until` is at most 7 days after the record's clock. An expired permit is ignored: the
  request goes to the ordinary queue of contact requests.
- **Renewal.** The author's client publishes the profile again when less than 2 days remain of the
  permit, and only while it is still a member. It does not renew on leaving, removal or ban.
- **Turning the setting off** publishes a new record without `permit`; the earlier permit stops counting
  from that record in the log order.
- **Auto-accept.** A node that receives a contact request from key K for a space G: if the author of a valid
  permit with key K, group G, is a member of G at the receiver's log, the request is accepted without
  asking the person. Otherwise it goes to the ordinary queue. A permit is never shown to anybody outside
  the space.

## 5. When it is published

- On joining a group and on creating one (the author's name and avatar as in the account).
- On a change of the author's own name or avatar in the account, and on turning the permit on: 30 seconds
  after the first change, with every change made meanwhile in one record. A change that comes within ten
  minutes of the author's last record in the group goes once those ten minutes are over (the sender keeps a
  second of margin). A permit that is taken back goes at once. The frequency rule of §2 is the same.
- The permit is included only while the setting is on (§4).
- When the name is erased and a record is already in the group, the author publishes one whose `name` is
  its own short ID (the first and the last 4 hex characters of the node ID around `…`), with no `avatar`
  and the permit as the setting says. With no record in the group nothing is published.

## 6. Older builds

A build that does not know kind 16 follows [versioning.md](versioning.md) §3.9: it stores, syncs and forwards
the record unchanged and never fails on it. Such a build shows the short key as before. Two limits of such a
build apply as to any unknown kind: the record is accepted only if its author may write messages, and at most
1000 unknown events per author are stored.

## 7. Security notes

- A member can name themselves like another member. The record is signed by its author, so it is attributable;
  the bidirectional characters are refused; look-alike letters are not.
- A permit is a promise of the author to the space's members: it lets a member of the space through to the
  author without a question. The author can turn it off at any time, and a removal or a ban of the author
  stops the renewal.
- The avatar is served with the record, not fetched: no address leaves the log.
