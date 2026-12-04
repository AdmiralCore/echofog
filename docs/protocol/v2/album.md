# Albums: several pictures as one (E29-ALBUM-1)

An album is 2 to 10 pictures or videos sent together with one caption. It adds **no field, frame or code** to the
protocol: it is made of messages and file offers that exist already, tied together by the JSON block every message
has (`metadata`). A receiver that does not know the block loses nothing.

## 1. In a group

An album of `n` files is `n` ordinary messages, each with one attachment (conversation-log §2.5, `att`), written one
after another by their author in one channel or thread. The metadata of each:

```json
{"album":{"id":"<32 hex digits: 16 random bytes>","i":0,"n":3}}
```

- `id` is the same in every message of the album; `i` is the place of this file, from 0; `n` is how many there are.
- The text of the message with `i = 0` is the caption. Every other message, and the first when there is no caption,
  has the file name as its text, as any file message does; a first text equal to the file name means no caption.
- Authorisation, serving, deletion, reactions and replies are those of the single messages: nothing is special.

**Showing.** Neighbouring messages of one author with one `id` are shown as one grid, in the order of `i`. The tag is
ignored, and the message shown as an ordinary file, when `id` is not 32 lowercase hex digits, `n` is not a whole number
from 2 to 10, `i` is not a whole number from 0 to `n - 1`, the message carries no file, or an earlier message of the
same run has the same `i`. Nothing is refused on receipt: a tag is a wish about the screen, never a rule of the log.

**Slow mode.** The rule is kept by the sender's app, as slow mode is. A file may follow in a channel in slow mode without
waiting the term when the sender's latest messages there are file messages with its album `id`, there are fewer than 10
of them, and the first of them is at most 30 s old. So an album is one step: the next message waits the term from its
last file. The sender prepares (reads and hashes) every file before it writes the first message, so the 30 s cover only
the writing.

## 2. In a direct chat

The sender offers each file over files/2 as any file (services.md), then writes one message to the chat:

```json
{"album":{"fids":["<32 hex>", "<32 hex>"],"nocap":true}}
```

- `fids`: 2 to 10 distinct file ids of offers of this sender to this contact, in the order shown.
- The text is the caption. Without one the text is `Альбом: <number of files>` and `nocap` is true.
- A receiver shows in the grid only the files for which it holds a transfer with **this chat and the same direction as
  the message** (an incoming message names incoming offers of that contact). Any other id shows as an unavailable tile.
  A block that is not of this form (fewer than 2 or more than 10 ids, a malformed or repeated id) is ignored and the
  message shown as text.

## 3. Pictures are not fetched to draw the grid

There are no thumbnails on the wire (a later task). A file that is not on the device is a tile with its name and size;
it is downloaded when the tile is opened, or by the user's own automatic download of pictures and video.

## 4. What an older app shows

- Group: `n` separate file messages, the first with the caption. Nothing is lost.
- Direct chat: one text message with the caption (or `Альбом: n`); the files are offered as any file and are listed among
  the files of the chat.
