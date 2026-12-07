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
- **Check.** Both screens show the code. The person answers "yes, the codes match" on the main device (and on the new one).
  Without a yes on the main device nothing is sent; a no on the new device means it never opens a package. An answer made by
  somebody who saw the invitation gives another code, so a person who compares sees it.
- **Package** (on `H("echofog/link/1/pkg" ‖ n)`): XChaCha20-Poly1305, AAD = `"echofog/link/1/pkg" ‖ ctx`, of
  `{v:1, root, copy?, list}`: `root` is the root of the account's key tree, 64 bytes, key then chain code (`identity.FromMaster`;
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
- **Not in this version:** the screens (2B-3).

## Removing a device (a lost phone)

The main device signs `devices/2` that names the lost key in `revoked` ([objects.md](objects.md) §6), with a number above
any it has seen, and publishes it.

- Only the main device signs the account's list; a list signed by a removed device is not taken, so it cannot put itself
  back. Who is removed and which list is taken: [objects.md](objects.md) §6.
- A removed device signs nothing, reads and writes no more, says so, and a profile made by a link erases itself. A
  linked device that is simply not in the newest list reads nothing new and waits.
- A removed device learns of it when the newer list reaches it (DHT, if the account is listed there, or a session).
- A lost main device is replaced only by a takeover from a profile restored from the recovery phrase; until it takes the
  account over, such a profile is listed nowhere and contacts do not take its keys.
- **Threat model.** Every device holds the account key (variant A). Removal cuts the lost device off for honest software;
  whoever extracted the key can still make a new device key and sign a takeover with it.
