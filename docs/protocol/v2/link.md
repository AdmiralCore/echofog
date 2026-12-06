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
- **Not in this version:** the channel (a guest node of the new device that reaches the main device through the entry servers,
  and its profile from `root`) is MULTIDEVICE-2B; the code and the tests use a channel interface. The new device must tell
  the person "this device gets full access to the account" before it shows the invitation.
