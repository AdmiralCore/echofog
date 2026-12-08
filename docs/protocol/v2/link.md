# link/1 — linking a new device to an account

One account key is on every device (variant A of MULTIDEVICE-SPEC-1); a device is told apart by its own device key and by its
place in the signed list `devices/2` ([objects.md](objects.md) §6). `link/1` puts a new device into that list and hands it
the account without the person typing the recovery phrase. It is a local, two-device exchange over a channel (direct, LAN or a relay mailbox);
the channel carries only names derived from the nonce and sealed blobs.

- **Invitation (the QR text)** `echofog://link/1?d=<device key>&k=<ephemeral X25519 key>&n=<nonce, 16 bytes>&e=<unix expiry>`,
  all binary parts base64url. The new device makes the key `k` for this one linking. The term is **2 minutes**; the main
  device refuses an invitation that has expired, or whose term is more than the term plus 10 s away.
- **Answer.** The main device (the primary one of the list, nobody else) makes its own X25519 key, puts its public key on
  channel name `H("echofog/link/1/offer" ‖ n)`, and derives with the new device `shared = X25519`; both compute
  `ctx = n ‖ k ‖ answer key ‖ d ‖ e` and from HKDF-SHA256(shared ‖ ctx, salt = n):
  the **code** (four bytes → six decimal digits) and the **key** of the package. The new device takes **the first answer
  only**.
- **Check.** The new device shows the code; the person **types it on the main device**, which does not show it, and says
  yes there. Without a yes with the right digits nothing is sent; a no on the new device means it never opens a package. An
  answer made by somebody who saw the invitation gives another code, so the digits of the own device do not fit it.
- **An invitation shown by somebody else.** The code does not protect from whoever made the invitation: both of its ends
  agree on it. A main device therefore takes an invitation only where the person asked to link a new device. Met anywhere
  else (a pasted or opened link, a link in a chat, its https form) it is only warned about and is never a link to press.
- **Package** (on `H("echofog/link/1/pkg" ‖ n)`): XChaCha20-Poly1305, AAD = `"echofog/link/1/pkg" ‖ ctx`, of
  `{v:1, root, copy?, list, card?}`: `card` is the card of the main device (below); `root` is the root of the account's key tree, 64 bytes, key then chain code (`identity.FromMaster`;
  a desktop keeps exactly this, a phone derives it from its phrase as the BIP-39 seed): the new device makes an ordinary
  profile from it, as a restore does, and the person sets its password; a profile made so has no phrase to show, `copy` is the copy of the account of ACCOUNT-EXPORT-1 as bytes (no password: the seal is the channel's), `list` is
  the new device list that already holds the new device, signed by the account key with `seq` above the known one
  (MULTIDEVICE-1), the new device **not** the primary one.
- **Once.** The main device remembers the nonce (an invitation is taken once; a second scan is refused) and sends one package
  per invitation. A package that is not sealed for this invitation, or was changed, does not open.
- **After.** The new device starts as a device that only reads (MULTIDEVICE-1) until `lane` exists (MULTIDEVICE-SPEC-1 step 5);
  the person can make it the primary one. The phrase stays the fallback way to bring an account to a device.
- **Channel.** The new device has no account yet, so before it shows the invitation it starts a **guest node**: a node with a
  throwaway account, held in memory, that reaches the entry servers like any new node and opens a link queue (a chat/2 `LinkIntro`
  of its own). The invitation then also carries `a` (the node ID of the guest) and `g` (that `LinkIntro`, base64url). The main
  device takes the link in and writes to the guest in **letters** of chat/2: the text of a letter is
  `fogl1|<name>|<i>/<n>|<base64 chunk>`, at most 3000 characters of chunk; a blob over 512 KB is refused (a copy of the account that
  does not fit is left out of the package; the account and the list still go). The guest puts letters together (first blob under a
  name stays) and runs the same steps on it. The guest lives at most twice the term of the invitation; it is stopped, and its
  throwaway key wiped, when the package is taken or the time is over; then the real node of the account starts.
- **Profile of the new device.** From `root` the device makes an ordinary profile: a desktop with `RecoverFromRoot` (the key
  manager keeps the root as a restore keeps it; the same node ID as the main device; the root is wiped after the write), a phone
  with a sealed file of the root in place of the sealed phrase. Such a profile has no phrase: where the phrase would be shown, the
  host says that it is kept on the main device, and no new phrase is ever made for it. The person sets the password of the new
  profile. An existing profile is never replaced. The copy of the account of the package is applied once the node runs (contacts,
  profile, notification choices, spaces by their invitations); a package without a copy leaves that for the main device later.
- **Cards.** After its real node is up the new device answers with its own card (below).
- **Not in this version:** the screens (2B-3).

## Cards: how the devices of one account reach each other

The devices share the node ID, and one that only reads is in no directory under a name of its own. So each says itself where
its letters go, in a **device card** of at most 4096 bytes:

`"EFDC" ‖ 0x01 ‖ key length (1) ‖ device key ‖ seq (8, big endian) ‖ intro length (2) ‖ intro ‖ signature`

The signature is the device key's over `"echofog/device-card/1" ‖ 0x00` and everything before it. `intro` is a chat/2
`LinkIntro` **without its device list** (the receiver has the account's, and a list with many removals would not fit): the
prekeys of the device, the anchors, and a queue of the device's own on its anchors that only the other devices are told
(renewed while the device runs).

A card is kept only when the signature holds, the key is in the signed list `devices/2` the receiver knows and not among its
`revoked` (and is not the receiver's own), the anchors are signed by the account, the prekeys are of that key, and `seq` is higher than that of the card kept.

- The main device puts its card into the package of the link. The new device, once its real node is up, writes its card to
  the queue named there; the main device keeps it and sends its own again if it has changed since the package.
- A device whose queue, anchors or prekeys change, and every device once in 7 days, makes a card with a higher `seq` and
  writes it to every device it has a card of.
- **The main device passes the cards on**: it writes to every device the cards of all the others, when one is new, when
  the card of the receiver is, and once in 7 days, with the list before the first one. So two linked devices reach each
  other, and go on doing so while the main one is away: each sends its own new card to every device it has a card of.
- The wire of a card is `metadata = "fogd1|" ‖ base64(card)` of a chat/2 letter ([sync.md](sync.md)). A card is taken
  from the device that signed it or from the main device of the present list; from any other it is dropped.
- **The record in the DHT**, for when no queue leads there any more, is left only by a node with a listener (a public
  node, a server): a hidden node stores nothing in the DHT ([dht.md](dht.md) §7), and this way is not there for it. Such
  a node, with other devices on its list, stores
  its card as `echofog/own-devices/1` (lifetime ≤ 30 days), **one record for each other device, sealed for that device
  alone**. The two device keys give a shared secret (X25519 over the Montgomery form of the Ed25519 keys); from it
  `HKDF-SHA256(info = "echofog/own-devices/1" ‖ 0x00 ‖ account ID ‖ key of the writer ‖ key of the reader)`, 64 bytes:
  the Ed25519 seed that signs the record and the sealing key. So nobody else, a removed device with the account key
  included, can find, read or write over it. The body is `OwnRecord{sealed}`: a 24-byte nonce and XChaCha20-Poly1305 of
  the card. A device looks for the record of another when it has no card of it, the card cannot be read, is older than
  8 days, or no queue of it took a letter (once in 10 minutes at most), and takes the card as any other.
- Everything on this channel, lists included, is taken only from a device on the receiver's present list; the list of a
  takeover only from the device that took over. A removed one is still written to, once, and is not heard.
- **The queue changes with every removal and takeover** (a removed device knew the ones there were). The queue left behind
  is read for 30 days, for copies of letters; a device list that lies in it is not taken. The device sends its new card to
  the devices that remain, and the main device sends the list again to a device whose card names a new queue.

## Removing a device (a lost phone)

The main device signs `devices/2` that names the lost key in `revoked` ([objects.md](objects.md) §6), with a number above
any it has seen, publishes it, and writes it to every other device **and to the removed one**, into the queue of its
card: `metadata = "fogd1list|" ‖ base64(list)`. It is taken by the rules of [objects.md](objects.md) §6.

- Only the main device signs the account's list; a list signed by a removed device is not taken, so it cannot put itself
  back. Who is removed and which list is taken: [objects.md](objects.md) §6.
- A removed device signs nothing, reads and writes no more, says so, and a profile made by a link erases itself. A
  linked device that is simply not in the newest list reads nothing new and waits.
- A removed device learns of it when the newer list reaches it (DHT, if the account is listed there, or a session).
- A lost main device is replaced only by a takeover from a profile restored from the recovery phrase; until it takes the
  account over, such a profile is listed nowhere and contacts do not take its keys.
- **Threat model.** Every device holds the account key (variant A). Removal cuts the lost device off for honest software;
  whoever extracted the key can still make a new device key and sign a takeover with it.
