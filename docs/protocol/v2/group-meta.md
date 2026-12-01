# Name and description of a group (conversation log kind 15)

A group is born with a name and a description in its signed genesis, which never changes. This record
of the group log changes both for everybody. It is application-level data: it travels inside the group
log, so only members see it, and no frame, service or card changes.

## 1. The record

`Event.kind = 15` (**group meta**), `Event.body`:

```
message GroupMetaBody {
  string name = 1;
  string description = 2;
}
```

- The record is the **whole** value: it replaces both fields. An empty `description` means none.
- The event is signed by its author like every event of the log, so whoever passes it on cannot change
  it. `target`, `reply_to`, `thread` and a channel in `ext` have no meaning and are ignored.
- Fields a build does not know are ignored; they stay in the stored event.

**Picture.** A group's picture is **not** part of this record: it is already a record of its own,
`PROFILE` (kind 9), which carries the picture inside the event (JPEG, PNG or WebP, at most 48 KiB),
so no file has to be fetched. Its rules do not change here; in particular it still takes the right to
manage channels.

## 2. Limits

Every receiver checks them again; a record that breaks one has no effect.

| What | Limit |
|---|---|
| body | at most 2048 bytes |
| `name` | 1 to 64 characters (Unicode code points); valid UTF-8; at least one character that shows (below); no white space at either end; no control character; no line or paragraph separator (U+2028, U+2029); no bidirectional override, embedding or isolate (U+202A–U+202E, U+2066–U+2069) |
| `description` | 0 to 256 characters; valid UTF-8; no control character except line feed; none of the bidirectional characters above |

The same limits hold when a group is made and when it is renamed (a line break written as CRLF is
stored as LF); U+2028 and U+2029 are in neither. **A character that shows** is any code point outside
this list, which is part of the protocol and does not follow the Unicode tables of a build: U+0020,
U+00A0, U+00AD, U+034F, U+061C, U+115F–U+1160, U+1680, U+17B4–U+17B5, U+180B–U+180F, U+2000–U+200F,
U+2028–U+202F, U+205F–U+206F, U+3000, U+3164, U+FE00–U+FE0F, U+FEFF, U+FFA0, U+1D173–U+1D17A,
U+E0000–U+E0FFF. Joiners and variation selectors inside a visible name stay.

The rules do not depend on the receiver's time, settings or language, so every member reaches the same
verdict.

**A copy without a body is never taken.** The log keeps some events without their body (deleted
messages): the signature covers the hash of the body, so anybody who has an event can make such a copy.
For kind 15 a receiver MUST NOT store it at all: it does not count in the version vector, and the sync
asks for the record again. Stored, it would stand for the record for good, and whoever passes events on
could hide a rename from a member.

## 3. Who may write it

- Only in a group (never in a direct chat).
- The author needs permission **manage group** (bit 8, `1 << 8`) **at the point of the log where the
  record stands**: the owner has it; among the built-in roles nobody else; a custom role may be given
  it. This is the permission the group service has always reserved for name, description and picture.
- Every member checks it when it applies the record, from the group's own membership history. A record
  of somebody without the right has no effect anywhere, whatever the author's own build did. It is kept
  as a refused event (it still counts in the version vector), and is weighed again when a membership
  change that sits earlier in the log arrives.
- **A demotion is not a cut-off.** Rights are judged at the place of the record in the log, and an
  author chooses the clock of what it signs. A changed build whose right was taken away by a change of
  role can still sign a record with an earlier clock, and members will take it, as with every other kind
  that takes a right. Whoever holds the right overrides it by renaming again: the later record wins. A
  removal or a ban with a cut-off sequence number does not fully close this either: it stops a new
  number from the removed one, but today's log does not stop a second record signed under a number
  already used, and does not apply the cut-off to membership records at all. These are gaps of the
  log itself, for every kind (a message too), not of this record; they are the task CONVLOG-CUTOFF-1.
- The general rules of the log hold: nothing written after the author's removal or past the close of
  the group takes effect. A timeout does not take the right away, as with changes of channels.
- A channel's permission overrides do not apply: the record is not in a channel.

## 4. Which record counts

Among the records that have effect, the last one **in the order of the log** counts (lamport, then
author, then sequence number: the rule of the other last-writer records). The order of arrival does not
matter. With no record in effect, the name and the description of the genesis count. A later demotion
does not undo a record that was allowed where it stands. An author who signs two records in one place
(the same lamport and sequence number) is shown by the one with the smaller event id.

Every place that shows the group to a member shows the current value: the list of chats, the group's
settings, notices and the title written into a group file. An **invitation link** still carries the
signed genesis, so a person who has not joined yet sees the name the group was born with; a member who
opens a link of the group sees the current one.

## 5. Older builds

A build that does not know kind 15 follows [versioning.md](versioning.md) §3.9: it stores, syncs and
forwards the record unchanged and never fails on it. It keeps showing the name of the genesis. Two
limits of such a build apply to the record as to any unknown kind: it is accepted only if its author
may write messages (a custom role with "manage group" but without "send" is refused there, and kept as
refused), and at most 1000 unknown events per author are stored.

A build that learns kind 15 after having stored such records MUST apply them: on the first read of a
group whose log was written before it knew the kind, it computes the group's views again from the
stored events.

## 6. Security notes

- A member with the right can rename the group to look like another one. The record is attributable:
  it is signed by its author. The bidirectional characters that reorder text on screen are refused;
  look-alike letters are not, as in the name a group is born with.
- The record is not content a moderator deletes: it is replaced by writing a new one.
- A member without the right can fill the log with refused records, as with any other kind that takes
  a right; each is bounded by the size of an event.
