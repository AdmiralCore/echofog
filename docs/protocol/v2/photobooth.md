# Photo booth of a call

Status: **application-layer format, version 1** (MSG-BOOTH-1). A member of a call takes a snapshot of the tiles
they see, as one picture with a frame, and may keep it or send it to a chat. The picture is made on the member's own
device from what their own screen shows. What the room gets is one ephemeral event of the registry
([call-events.md](call-events.md) §3): "somebody took a snapshot". No picture, no tile content and no name of a
tile leaves the device. It adds no proto field, no frame and no number.

The key words MUST, MUST NOT, SHOULD and MAY are used as in RFC 2119 and RFC 8174.

## 1. The event `snap`

`{"v":1,"k":"snap","g":"<group>","r":"<room>","c":"<call id>","e":{"n":6}}`

| Member | Meaning |
|---|---|
| `e.n` | the number of tiles in the snapshot, an integer 1..36 |

The entry of the registry: size 512 bytes, rate **1 per 10 seconds per sender per room**, who `member`, room switch
`snap`, never in the log, screen event `callsnap` with `snapTiles`. A payload with anything but an integer `n` in range
is dropped; members of `e` that are not `n` are ignored but count toward the size. Steps 1 to 8 of call-events.md §3.1
apply unchanged: the receiver is the judge, a refusal is silence, an older reader ignores the kind (§8).

## 2. Honesty and the room's switch

- A member takes a snapshot of **what they see**, never of what they do not: the booth draws the tiles that are on the
  member's own screen.
- **No secret snapshots.** The event is sent *before* the picture is made: the node asks the room first
  (`BoothSnap`), and only a granted request lets the picture be saved or sent. A member whose request is refused (the
  switch is off, or one snapshot was taken less than 10 seconds ago) has no picture to save: the core refuses the
  save and the send (§4), not only the screen.
- The room's switch `snap` turns the booth off. A moderator sets it ([call-events.md](call-events.md) §5). With the
  switch off the button is not shown and the node refuses `BoothSnap`.
- **What this does not do:** it does not stop a member from recording the screen, photographing it, or capturing a
  window by other means. The screen says so in words next to the button.

## 3. The picture and the frame (local)

- The picture is a grid of the visible tiles (1..36), the tile size 320x180, at most 6 columns, with a frame. It is
  assembled by the screen, on a canvas, from the frames the screen already holds. No tile is read from the network for it.
- The **frame** is built only from this whitelist of fields: `title` (the group's name, at most 40 characters),
  `subtitle` (the room's name, at most 40), `accent` (a colour `#rrggbb`), `date` (the local date). A field that is not in
  the whitelist, a text with control characters and a colour that is not `#rrggbb` are dropped; the frame never holds
  a member's name, an ID, a link or an address.
- Export is PNG. The file is at most 8 MiB.

## 4. The node

`BoothSnap(group, room, callID, tiles)` checks the room's switch, sends the event (the sender's own rate applies) and
on success gives one **grant**, valid for 60 seconds and for one picture. `BoothSavePNG(data)` refuses without a grant; a PNG is checked by its signature and size before it is
written, and the file is made new (never over an existing one). `SendBoothToChat`, `ExportBooth` and `DiscardBooth` take only a path of a
picture that `BoothSavePNG` wrote (a regular file named `booth-*.png` directly in the node's own booth folder): the
grant was for making the picture, and a picture already made may be sent or exported again without a new one. The picture goes to a chat as an ordinary file transfer (files/2); the call is told nothing more.

## 5. An older reader

An older node ignores the kind `snap` and the switch name; it draws nothing and refuses nothing. Nothing in the call
depends on it.
