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

## 3. Thumbnails: the `thumb` key of `metadata`

A picture is drawn before it is fetched from a thumbnail that travels in the `metadata` of the message. Nothing else
on the wire changes: no field, frame or code. A receiver that does not know the key ignores it.

One thumbnail is

```json
{"m":"image/jpeg","w":192,"h":128,"b":"<base64, standard alphabet, padded>"}
```

- `m`: `image/jpeg` or `image/webp`, the type of the bytes in `b`;
- `w`, `h`: the size of that picture in pixels, each from 1 to 192.

**Where.**

- A message of a group that carries one picture or video, in an album or alone: `"thumb"` is one thumbnail, at most
  **6 KiB** of picture bytes. It stands beside any other key (`album`).
- The album message of a direct chat: `"thumb"` is a list with one place for each id of `album.fids`, in the same
  order; a place without a thumbnail is `null`. At most **3 KiB** each and **30 KiB** together. The metadata of a
  message holds 16 KiB (conversation-log), so this sender shares 11 KiB among the pictures.
- A single file of a direct chat has no message in the chat that could carry one: it has none.

**Sender.** The thumbnail is always made anew on the sending device: the picture is decoded, scaled down, turned
upright and encoded again, so that no EXIF or other data of the original travels with it. The bytes of the original
are never copied. This sender makes JPEG, from JPEG, PNG and GIF pictures of at most 24 million pixels and 60 MiB; any
other file goes without. A thumbnail that would not fit the metadata is left out and the message goes without it.

**Receiver.** The key is the bytes of somebody else. In this order: the length of `b` is checked against the bound
before it is decoded; `m` is one of the two types and the bytes have that signature (nothing else, SVG and HTML
included, is ever drawn); the size is read from the picture's own header, must be 1 to 192 on each side and equal to
`w` and `h`. A JPEG has exactly one frame header before its first scan; a WebP is a still picture with one image chunk,
and a canvas, if it names one, of the same size. Only a message whose file is a picture or a video shows one. What
fails is dropped without a word and the tile is drawn as without it. A thumbnail is drawn only as the source of an
image element (a `data:` or `blob:` URL), never as markup. The older keys of a file's thumbnail (`custom.thumb`,
`group_file.thumb`) are held to the same rule with their own bound of 16 KiB.

**The grid.** Every picture of an album has a tile. A file that is on the device is drawn from itself (its thumbnail
until it is read); any other from its thumbnail, or as a tile with its name and size. Drawing fetches nothing: a file
is downloaded when its tile is opened, or by the user's own automatic download of pictures and video.

## 4. What an older app shows

- Group: `n` separate file messages, the first with the caption. Nothing is lost.
- Direct chat: one text message with the caption (or `Альбом: n`); the files are offered as any file and are listed among
  the files of the chat.
