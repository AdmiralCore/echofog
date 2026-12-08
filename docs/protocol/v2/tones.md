# Tones: how a text message looks

Status: **application-layer format, version 1** (MSG-TONE-1). This document defines the optional
tone of a chat message. It is not a wire-protocol layer: the tone is a member of the same
`metadata` JSON object that already carries a drawing ([doodles.md](doodles.md)). That string is
`convlog.MsgBody.metadata` (field 3), the body of a `convlog.Event`, and that event is what
`PersonalMessageProto.conv_event` (field 9) carries ([services.md](services.md) §4.3). The event is
already sealed and authenticated by chat/2. Nothing new is sent on the wire, no proto field or
number changes, and no server stores or inspects the tone.

A tone is a **hint for the view**. The text of the message stays the truth: an older client, a
client that does not know the tone, and a log reader all show the text as it was written.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be
interpreted as described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. Where a tone lives

The tone is a member of the message's `metadata` string:

```json
{"tone":"whisper"}
```

- `metadata` MUST be a JSON object. The `tone` member MUST be a JSON string.
- The value is one of the nine codes of §2: lowercase ASCII, at most 16 bytes.
- The code is the name of the tone. Codes are stable forever and are never translated or shown to
  people: the interface shows its own word for the tone.
- Other top-level members of the same object are not touched. A message MAY carry a drawing and a
  tone at once; the drawing is read by [doodles.md](doodles.md), the tone by this document:

  ```json
  {"doodle":{"v":1,"layer":0,"strokes":[...]},"tone":"joy"}
  ```

- The tone adds no event, no frame, no field and no bytes of its own: it rides in the message that
  was going to be sent anyway.

## 2. The nine tones

| Code | What it says | Static look | Animation |
|---|---|---|---|
| `whisper` | quiet, for one person | smaller, half-transparent | fades in slowly and dims |
| `shout` | loud | larger, bold | shakes |
| `cry` | tears | cool tint | letters slide down, as if dripping |
| `sad` | low mood | grey, slightly lowered | sinks |
| `scared` | fear | pale | trembles quickly |
| `joy` | cheer | warm colour | bounces |
| `sarcasm` | irony | italic, slightly tilted | a slow "squint" tilt |
| `love` | affection | warm pink | small hearts float up |
| `mystic` | mystery | soft glow, wider letter spacing | slow pulse |

The numbers are not part of the format: there are no numeric codes on the wire, so a new tone can
only ever be a new name. The static look is what a reader shows when animation is off; the
animation is decoration.

## 3. Reading a tone

A reader, in order:

1. If `metadata` is empty, is not a JSON object, has no `tone` member, or `tone` is not a string —
   the message is ordinary text. This is not an error: the message is shown, never dropped.
2. If the value is not one of the nine codes of §2 (an unknown tone, perhaps from a newer client) —
   ordinary text. A reader MUST NOT show the code itself, replace the text with it, or refuse the
   message.
3. The static look of a known tone is applied to the message text. The animation of §2 runs unless
   motion is reduced (§8).
4. A tone on a deleted or withheld message is not shown: the deletion line replaces the text.
5. A tone on a message that carries a drawing styles the fallback text or the picture's caption,
   never the strokes.

A tone MUST NOT change the text, its characters, the order of messages, the time, the thread, the
reactions, the delivery state or the search. It is not part of the content: two clients that
disagree about a tone still show the same conversation.

An older client ignores the `tone` member as an unknown member of a JSON object it partially
understands, and shows the text. It MUST NOT show an error or an empty bubble. Nothing else is
required of it.

## 4. Sending

**Menu.** The composer offers the tones next to the send button: a separate button, marked with the
tone of the next message, sits beside send. The first press on it opens the list of the nine tones
(and "ordinary"), the second press chooses one. Two presses in total, no dialog and no settings
screen. A press on send sends with the chosen tone. The chosen tone applies to the next message and
resets after it is sent — after the message has gone out, so a send that failed keeps it for
another try. Sending with "ordinary" means no `tone` member at all. Switching to another chat takes
the chosen tone back: it belongs to the message being written, not to the client.

**Quick input.** Two prefixes in the text itself:

- a message whose text begins with `!!` followed by at least one non-space character is sent with
  the tone `shout`; the two characters and at most one following space are removed from the text;
- the same with `..` and the tone `whisper`;
- otherwise the characters are ordinary text. In particular `!!` alone, `..` alone, `!!   ` (only
  spaces after the prefix), `!!!` and `...` (a third `!` or `.` right after the prefix) and a
  prefix in the middle of a line are not special;
- a quick prefix wins over the tone chosen in the menu: the person typed it just now;
- the prefix is removed **before** sending, so recipients, the log and older clients see clean text
  without the two characters; the tone travels in `metadata`.

Examples: `!!привет` and `!! привет` are sent as `привет` with `shout`; `..тихо` is `тихо` with
`whisper`; `!!` alone stays the text `!!`. The caption of a drawing is the message's text too, so
the same prefixes are taken off it and give it a tone.

**What a tone does not do.** A tone does not make a message sendable when the text is empty (a
message still needs its text, and a drawing still needs its fallback text), does not bypass slow
mode or any other rate limit, does not add a second event, and does not change an existing message:
editing changes the text only, and the tone chosen when the message was sent stays. A tone makes no
sound.

## 5. Limits and frequency

| Limit | Value | When exceeded |
|---|---|---|
| tone code | one of the nine names of §2, at most 16 bytes | sender refuses to set it; reader shows ordinary text |
| metadata of a message with a tone | the message's existing budget (16 KiB, `convlog.MaxTextLen`) | sender refuses; reader shows ordinary text |
| message text | unchanged (16 KiB in the log; the envelope is padded to 57344 bytes, services.md §4.3) | as for any message |
| frequency | unchanged: the chat's slow mode and message limits | the send is refused as for any message |

A tone is not an event of its own and cannot be repeated more often than messages: there is nothing
to rate-limit beyond the message itself. Quick inputs do not let a person send faster or more than
the chat allows. Animation runs on the reader's device and costs no network traffic.

## 6. Forwarding and import

- A forward copies the whole `metadata` string unchanged. It MUST keep a `tone` member even if the
  forwarding client does not know that tone, so that a message written by a newer client keeps its
  look when it passes through an older one.
- Importing history (MSG-IMPORT-1) keeps the `metadata` of the imported messages. An importer MUST
  NOT invent a tone for a message whose source has none.
- Copying the text by hand does not copy the tone: the tone is not in the text. A person may choose
  a new tone for a forward; that replaces the old one.
- A tone is never moved into the text and never encoded into it, so any path that carries the text
  and the metadata carries the tone.

## 7. Search

Search matches the message text (and a file's name). The tone is never part of the search string:
searching for `shout` does not find every shout, and a tone never hides a message from a search for
its words. The text is stored exactly as it was sent; a tone changes only how it is drawn.

## 8. Motion

When the system asks for reduced motion (`prefers-reduced-motion: reduce`) or the person turned on
the client's own **reduce motion** switch (the one of MSG-FUN-1), a client MUST NOT animate the
tone. The static look of §2 stays: size, weight, colour, italics, glow and spacing still tell the
tones apart. The same rule as for drawings: either setting disables the animation, never the text
or the static look. A tone never has an animation that a person must press to stop.

Tone animation MUST NOT move other messages: it uses transform, opacity and text-shadow of the
message's own text, not layout, height or scroll position. A tone may paint a drop or a glow in the
letters themselves; the block of text stays where it is.

## 9. Example

A whisper typed with the quick prefix:

```
text typed:     ..только между нами
text sent:      только между нами
metadata:       {"tone":"whisper"}
```

A joke with a drawing and a tone:

```json
{"doodle":{"v":1,"layer":0,"strokes":[{"t":0,"w":6,"c":2,"p":"ABAAgAICMAAA"}]},"tone":"sarcasm"}
```

An unknown tone from a newer client — `{"tone":"opera"}` — is ordinary text for this version. A
message with no `metadata`, or with metadata that has no `tone`, is ordinary text too.

## 10. Not in this version

- Custom or per-community tones: the nine codes are fixed; a community theme does not add one.
- Tone as a reaction, a sticker, or a property of a file, a call or a voice message.
- A burst of identical reactions: it is counted from the reactions, never from a tone (see
  [combos.md](combos.md)).
- Tone in notifications, sounds or the chat-list preview: the preview shows the text.
- Different fonts per tone, or tone-specific colours outside the static look of §2.
- A tone stored in the attachment or as a file: it stays a few bytes inside `metadata`.
- Any server-side storage, search or filtering of tones: there is none; the journal is local and
  the message travels peer to peer.
