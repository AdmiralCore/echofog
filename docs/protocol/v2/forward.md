# Forwarded messages

A forward is an ordinary new message of the target chat. It adds no event, no frame and no proto field:
the mark is one member of the `metadata` string (`convlog.MsgBody` field 3), next to a tone
([tones.md](tones.md)) or a drawing ([doodles.md](doodles.md)).

```json
{"fwd":{"from":"Аня"},"tone":"joy"}
```

## Sending

- The `metadata` of the copy is built anew; the source string is never copied. Only these members travel:
  - `tone`, when it is a string;
  - `doodle`, only an original drawing: `layer` 0 (or absent) and no `ref`. The copy holds `v`, `layer` and
    `strokes`; `base` and anything else stays behind;
  - `fwd`, rebuilt with the one member `from`.

  Every other member is dropped: it may hold an ID of the source chat.
- `fwd.from` names the author: the name the author published, else a short ID (the first 8 hex characters
  of the node ID). A name the forwarding person gave a contact MUST NOT be used.
- The mark MUST NOT hold a chat ID, a message ID or a link to the source.
- A source that already has a valid `fwd.from` keeps that name: a forward of a forward names the first author.
- Mentions, the reply target and the thread are not copied.
- Not forwarded: deleted, withheld and service messages, calls, game moves (`phone`), voice messages (`voice`),
  a drawing layer above 0, a drawing kept in a file (`ref`) or one that is not an object, and a message whose
  `metadata` is not a JSON object.
- The copy obeys the rights, the slow mode and the timeouts of the target chat. A drawing keeps its
  4096-byte budget with the mark in it, else it is not forwarded.
- A file is sent anew from the copy on the device, under its name, and only if its Merkle root is still
  that of the source. In a space it is the attachment of the marked message. A file offer to a contact has
  no `metadata`: the offer is sent first, and the marked caption follows only when the file was offered.

## Reading

`fwd.from` MUST be a string of 1 to 64 characters without control characters; otherwise the mark is
ignored and the message is ordinary. The mark is a statement of the sender and is not proof of authorship.
A client that does not know `fwd` shows the message without it.
