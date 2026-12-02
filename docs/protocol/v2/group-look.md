# Look of a group (conversation log kind 17)

A group can have a look: a preset (theme, accent, message shape, backgrounds) that every member's screen applies
inside the space of this group. This record of the group log carries it. It is application-level data: it travels
inside the group log, so only members see it, and no frame, service or card changes. The core never reads the
preset; the screen parses and checks it.

## 1. The record

`Event.kind = 17` (**group look**), `Event.body`:

```
message GroupLookBody {
  bytes preset = 1;   // the bytes of a preset; the core does not read them (JSON v1 in the desktop screen)
  bytes fid    = 2;   // 16 bytes: a file of this group that holds the picture or the video of the preset; none: absent
}
```

- The record is the **whole** value: it replaces both fields. An **empty `preset` takes the look away**: the group
  has no look until the next record.
- The event is signed by its author like every event of the log, so whoever passes it on cannot change it.
  `target`, `reply_to`, `thread` and a channel in `ext` have no meaning and are ignored.
- Fields a build does not know are ignored; they stay in the stored event.
- **Media is a reference, never bytes.** `fid` names a file of the group, which travels the way every file of the
  group does (the group's file distribution, with its own rights and limits). The record carries no picture and no
  video of its own.

## 2. Limits

Every receiver checks them again; a record that breaks one has no effect.

| What | Limit |
|---|---|
| `preset` | at most 32 768 bytes (`MaxGroupLookJSON`) |
| `fid` | absent, or exactly 16 bytes |
| body | at most 32 832 bytes |

An event is at most 64 KiB with its signature and header (`MaxEventSize`), so a preset of 64 KiB cannot fit: the
limit is 32 KiB. The rules do not depend on the receiver's time, settings or language. The receiver does **not**
parse the preset: a preset the screen refuses is not a record that has no effect, it is a record the screen
ignores (§7).

**A copy without a body is never taken** (as for kind 15, group-meta.md §2): it is not stored, does not count in the
version vector, and the sync asks for the record again.

## 3. Who may write it

- Only in a group (never in a direct chat).
- The author needs the permission **manage group** (bit 8, `1 << 8`) **at the point of the log where the record
  stands** — the same permission that changes the name and the description (group-meta.md §3): the owner has it;
  among the built-in roles nobody else; a custom role may be given it.
- Every member checks it when it applies the record, from the group's own membership history. A record of somebody
  without the right has no effect anywhere; it is kept as a refused event.
- The general rules of the log hold: nothing written after the author's removal or past the close of the group takes
  effect. A timeout does not take the right away. A channel's permission overrides do not apply: the record is not
  in a channel.
- A demotion is not a cut-off: the same gap as for kind 15 (group-meta.md §3) and for every kind that takes a right.

## 4. Which record counts

Among the records that have effect, the last one **in the order of the log** counts (lamport, then author, then
sequence number). The order of arrival does not matter; an older record that arrives later does not replace a newer
one. An author who signs two records in one place is shown by the one with the smaller event id. With no record in
effect the group has no look.

Stored under the key prefix `cl/u/` (per group), next to `cl/h/` (name and description). A group that is forgotten
leaves no look behind.

## 5. What the application layer gives

`SetGroupLook(group, preset, fid)` (the right above; `preset` ≤ 32 KiB, `fid` 32 hex digits or empty),
`GroupLook(group)` → `{preset, fid, by, at}` (`at` in ms; an empty `preset` means none), and the group event
`look` when the record of a group changes. The core refuses a bad size or a bad `fid` (`bad group data`) and a
missing right (`no right`).

## 5a. The media message and the service mark

The file of a look travels as an attachment of a message of the group (conversation-log §2.5: `att`, field 6 of the
`MSG` body). That message carries one more optional field, **`silent` (field 7, varint, `1` = true)**: a *service
message*. `SetGroupLook` itself does not write it; `PutGroupLookFile` does.

Rules of the core (`convlog`), by the replica that applies the event:

1. The mark counts only on a message that has an attachment, is in a group, is not a comment in a thread, **and whose
   author holds the right to publish the look** (the right of §3, "manage group", in the channel it is posted to).
   In every other case the field is ignored and the event is an ordinary message. Nobody else can hide a message by
   setting it (the mark is read from the signed event, the right from the log at that point).
2. A message with the mark is kept in the history and is served by the file distribution like any attachment
   (`AttachmentIn` finds it). It is **not** the last message of the chat or of its channel (`last_id`, `last_ts`,
   `last_lamport` do not move), it adds **nothing to unread or mentions** (not on arrival, not on a rebuild, not
   when the read point moves), and the app raises **no notification** for it.
3. The view of the message for a screen carries `silent: true`; a screen hides the message by this flag, never by
   its file name.
4. An older build does not know field 7: it skips it and treats the message as an ordinary one (a visible
   attachment); nothing else breaks.

Reference bytes of the body of such a message (text `a.png`; attachment: file id sixteen bytes `07`, size 1, Merkle
root thirty-two bytes `09`, name `a.png`, mime `image/png`):

```
0a 05 612e706e67                              field 1: text "a.png"
32 48 ...                                     field 6: the attachment (72 bytes)
38 01                                         field 7: silent = true
```

The whole body is `0a05612e706e67` + `3248` + `0a10` + `07`×16 + `1001` + `1a20` + `09`×32 + `2205612e706e67` +
`2a09696d6167652f706e67` + `3801`. Pinned by `TestSilentBodyReferenceBytes`; the rules by
`TestSilentAttachmentCountsNowhere`, `TestSilentMarkOfAMemberWithoutTheRightIsIgnored`,
`TestSilentMarkWithoutAFileIsIgnored`, `TestSilentAttachmentIsNotCountedAfterARebuildOrMarkRead`.

## 6. Reference bytes

The body of a record with the preset `{"v":1}` (7 bytes) and a file id of sixteen bytes `07`:

```
0a 07 7b2276223a317d      field 1 (bytes, 7): {"v":1}
12 10 07070707070707070707070707070707      field 2 (bytes, 16): the file id
```

`0a077b2276223a317d121007070707070707070707070707070707` — and without a file, `0a077b2276223a317d`. Pinned by
`TestGroupLookBodyReferenceBytes`.

## 7. What a screen does with it

The screen parses the preset with the same schema it uses for presets of its own and from files: white-listed
fields, colours only as `#rrggbb`, numbers inside the sliders' ranges, no CSS, no URL, no HTML. A preset that does
not parse is ignored silently and the member's own look stays. Media is shown only after the file of the group
(`fid`) arrives and passes the screen's check of the type by its signature and its size. A screen shows the look
only inside the space of this group; a member may switch it off.

## 8. Older builds

A build that does not know kind 17 follows versioning.md §3.9: it stores, syncs and forwards the record unchanged
and never fails on it, and it shows no look. A build that learns kind 17 after having stored such records MUST apply
them: on the first read of a group whose views were computed before it knew the kind, it computes them again from the
stored events (the apply generation).

## 9. Security notes

- **No amplification.** The record is one event of the group log and travels like every other one: as the
  `conv_event` of a personal message (chat/2) to each member, to at most `MaxFanout` members of a large group (the
  rest get it by sync). It adds no frame, no service and no reply. Its size is bounded below the size of an event
  (32 KiB of preset), the same bound a message has, so it opens no class of traffic a message does not: a manager
  who republishes it repeatedly is limited like any member who sends messages, by the receiver's per-sender rate
  limit (what is dropped comes again by sync, once). The only fetch it can cause is the file of the group in `fid`,
  through the file distribution that already has its rights and limits; a screen fetches it only when the look is
  switched on.
- **What a relay sees.** A mailbox relay carries the sealed personal message and sees what it sees for any message
  of that size to that recipient: not the kind of the event, not the preset, not the file id. The record has no
  frame of its own for a relay or a node to tell it apart.
- **No leak outside the group.** The look is in the group log only: not in the card, not in an invitation (the link
  carries the signed genesis, not the look), not in the group file's header. A member's own look is not written by
  this record at all. A preset that arrives is applied inside the space of this group only.
- **Whoever may rename may restyle.** A member with the right can make a group look like another one; the record is
  attributable (signed) and replaced by writing a new one. Nothing in the preset is code: the screen's schema allows
  no CSS, URL or HTML.
- **A member without the right** can fill the log with refused records, as with every kind that takes a right; each
  is bounded by the size of an event.
- `fid` is a reference only: the core does not check that it names a file of this group. The screen fetches it
  through the file distribution of this group, which decides by its own rights; a `fid` that is not a file of the
  group is simply not found.

- **The mark cannot hide spam.** A message is silent only when its author holds the right to publish the look; for anyone
  else the mark is ignored and the message is counted, shown and notified like any other. A manager can hide only what
  a manager may already post, and the file itself is still limited by the file distribution.
