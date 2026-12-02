# Going back in a stream and clips

Status: MSG-REWIND-1a (the buffer, in the core) and MSG-REWIND-1b (the screen, the `clip` event and the gate).

A viewer who watches a stream can go back in it and cut a clip. Nothing of this is on the wire except one
small ephemeral note (§4). The buffer and the clip are the viewer's own and stay on the viewer's device.

## 1. The buffer

The viewer's node keeps, for each watched stream, a ring of the stream's encoded RTP groups (package
`internal/services/call/rewind`). Nothing is decoded or re-encoded to keep it. The ring has a memory budget,
so the **window** (how far back one can go) depends on the stream: on a light stream it is long, on 4K60 it is
short. The node reports the window it really has (`RewindStatus.Window.Span`); the screen shows that number
and never a promise.

Going back lands on a key picture. The real distance can therefore be a little more than the one asked for; the
screen says so. The step of the landing equals the interval of the key pictures the source makes for the buffer:
up to 10 s (a key picture is asked of the encoder every 10 s, counted from the last one made for any reason, and not
while the sender's rate control is cutting, 30 s at most), so a landing can be up to 10 s earlier than asked. Nothing
of this is on the wire. When the asked distance is longer than the window, the node goes as far as the oldest kept key
picture and the screen says that the window is shorter than asked.

The ring exists only where the viewer can keep it: **not on Android and iOS** (build tags `!android && !ios`).
There the calls of the API return `ErrNoWindow`, the status says `supported: false`, and the screen draws no bar.

## 2. The bar

Over the main picture of a stream that is watched (not one's own stream):

- the mark **LIVE** (В ЭФИР) when the viewer is at the live edge; behind it, a button that says how far behind
  the viewer is and that returns to live in **one press**;
- **−10 s** and **−30 s**, enabled only when the window holds that much; **+10 s** when behind;
- the keys **←** and **→**: back and forward by 10 s, only while this tile is the main picture and the focus
  is not in a text field; no modifier key;
- the text of the real window;
- the **clip** button (§3), absent when clips are off.

Audio follows the picture: the node moves the sound of the stream with it. A press acts at once; with the
setting of reduced motion the bar has no transition.

## 3. A clip

A clip is 1 to 30 seconds (the screen offers 10, 20 and 30, as far as the window allows). The node cuts the
buffer into an MP4 file in the clips folder (`ExportClip`); the screen shows the file in a preview, with its
size (a note from 50 MB), and the viewer sends it to the chat of the call as an **ordinary file**, or discards
it. A clip that was neither sent nor discarded is removed when the dialog closes. The clip has the picture and
sound of the stream; the voices of the call are not in it.

Sending checks the switch again: a room that turned clips off after the cut does not get the file.

## 4. The `clip` event and the room switch

The type `clip` is in the registry of [call-events.md](call-events.md) §3.

| Member | Meaning |
|---|---|
| `e.s` | the stream's ID, 1..64 characters, no control characters |
| `e.n` | seconds, 1..30 |

Who: a member. Rate: 1 per 5 s per sender in a room. Size: the limit of the channel. Never in the log. The
screen event is `callclip`: the tile shows for a few seconds that a clip of N seconds was cut, and by whom.
The event does not carry the clip, and sending it is not a condition of cutting one.

The switch **`clip`** (§5 of call-events.md) is set by a moderator of the room and is repeated for late
entry like the other switches. It turns clips off for the room.

## 5. Where the ban is enforced

Not in the interface only. The node puts a **gate** on the call layer (`CallManager.SetClipGate`): the gate
asks the application whether the room (or the group) of the call allows clips, and `ExportClip` returns
`ErrClipsForbidden` when it does not, **whatever the screen shows**. The gate is read at every export. The
per-stream ban of the core (`SetClipsAllowed`) holds as well. With the room's switch off the screen has no
clip button and says why.

Limits, said plainly:

- **A ban does not protect against screen recording**, nor against a client that has been modified. The text in
  the screen says so. The ban keeps honest clients from making a clip and tells the room that the room's rule
  is clips off.
- The switch is set by a moderator or the host of the room, not by the one who broadcasts the stream.
- A node that entered the room after the moderator set the switch treats clips as allowed until it hears the
  setting (at most one `alive`, about 45 seconds; call-events.md §5.1).
- A call of two (no room) has no room switch: clips are allowed there; only the per-stream ban can apply.

## 6. Tests

`internal/services/call` (gate), `internal/v2/app` (type `clip`, decoder bounds, the gate's reading of the
switch), `pkg/api/node` (API, folder check of the clip paths), `frontend/test/rewind.test.mjs` (bar states,
seek plan, keys, texts, guards).
