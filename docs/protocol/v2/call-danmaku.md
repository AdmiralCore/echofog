# Running comments over a stream

Status: **application-layer format, version 1** (MSG-DANMAKU-1). A running comment is a short line of
text that anybody in a call sends and everybody sees run across the picture of a stream, from right to
left. It is an ephemeral event of the registry in [call-events.md](call-events.md): it is never written to the
conversation log, never shown in a history or a feed or found by a search, and a member who was not in the
call never sees it. It is not a chat message: it has no author line, no reaction and no thread.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be
interpreted as described in RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. The event

Kind `danmaku`, in the call announcement of [call-events.md](call-events.md) §1, with the payload in `e`:

```json
{"v":1,"k":"danmaku","g":"<group>","r":"<room>","c":"<call id>","e":{"text":"это был бой","tone":"shout"}}
```

| Member of `e` | Type | Meaning |
|---|---|---|
| `text` | string | the comment, §2 |
| `tone` | string | OPTIONAL: one of the nine codes of [tones.md](tones.md) §2; an unknown code is read as no tone |

## 2. The text

- `text` MUST be a string of **1 to 60 characters** (Unicode scalar values), counted after removing the spaces
  at both ends. An empty text, or a longer one, drops the event whole: it is not cut to fit.
- `text` MUST NOT contain a control character (U+0000..U+001F, U+007F..U+009F), a line or paragraph
  separator (U+2028, U+2029) or a bidirectional override or isolate (U+202A..U+202E, U+2066..U+2069): a comment
  is one line, and it cannot turn the order of the letters around. An event with one is dropped.
- `text` MUST show something and stay small. It MUST NOT contain an invisible formatting character (Unicode category Cf: zero
  width space and joiners, direction marks, word joiner, soft hyphen, byte order mark, Arabic letter mark); the one exception is
  the zero width joiner (U+200D) that an emoji sequence needs. More than **two combining marks in a row** make a letter grow out
  of its track, so they drop the event, and a text of marks and joiners only, with no visible character, drops it too.
- The text is plain text. A client MUST NOT interpret it as markup, a link or a command.

## 3. How a comment runs

The rules below belong to the reader's screen; they are not on the wire.

- **Tracks.** The picture is divided into horizontal tracks of one comment's height (RECOMMENDED 28 px at
  100 % scale). The tracks lie in the top four-fifths of the frame and **start below the player's own controls**
  (RECOMMENDED 44 px from the top of the frame: the title, the LIVE mark and the buttons), so a comment never runs over them. A comment runs on one track. Two comments never overlap:
  a new one takes a track only if the last comment on it has **entered completely** (its tail is inside the
  frame) and **will not be caught up** before it leaves (the new one is not faster, or the last one leaves
  before the new one could reach it). If no track is free the comment is **dropped on this screen**; it is not
  queued, so a flood cannot build a queue.
- **Speed grows with length.** A comment crosses the frame in `9 − 0.06 × n` seconds, `n` being its length in
  characters (so 9 s for a short one and 5.4 s for sixty characters): longer text goes faster, so it is
  still readable and does not stay long.
- **Tone changes the look**, never the text: `whisper` smaller and half-transparent, `shout` larger and bold,
  `cry` cool tint, `sad` grey, `scared` pale, `joy` warm, `sarcasm` italic, `love` pink, `mystic` soft glow.
  A client that does not know the tone shows the text plainly.
- A screen shows at most **12 comments at once**.
- Coordinates and the frame are those of [call-scrawls.md](call-scrawls.md) §2: a comment runs across the video
  frame, not across the window.

## 4. Who, how fast, and the switches

- **Who:** any member of the call (`who` = member).
- **Rate:** at most **1 comment per 2 seconds per sender per room**, counted by the receiver. A faster one is
  dropped.
- **Size:** the whole message MUST NOT exceed 512 bytes.
- **Room switch:** `danmaku` ([call-events.md](call-events.md) §5), set by a moderator of the room. While it is off no node
  shows a comment and no node sends one.
- **Each viewer** has a local switch that hides comments on their own screen; it is never sent to anybody. The room
  switch is **set by a moderator of the room**: the host of a stream can turn comments off for the room only when they
  also moderate it.
- **A word filter** is not part of this version. The community lists of the moderation specification are not in
  the protocol yet, and a filter that is not the community's own would be a second, hidden rule.

## 5. Still view

When the system asks for reduced motion, or the user has turned motion off in the app (`.still`), comments do
not run: the screen shows the latest three comments as lines at the bottom of the frame, each for four seconds,
and nothing moves or flashes.

## 6. An older reader

An older node does not know the kind `danmaku` and ignores it ([call-events.md](call-events.md) §8).
