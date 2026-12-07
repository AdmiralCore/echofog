# Addressing a chat recipient without the DHT (CHAT-ADDR-1)

Status: accepted for implementation (reports/CHAT-ADDR-1-spec-accept.md, remarks Z1–Z12; architect decisions Z1–Z5 applied below).
Class A (trust inputs of a send: stale/forged address data, rollback, metadata, resource limits).
Local behaviour of the node: **no frame, no field, no wire number changes.** The client side of BUNDLE_GET/BUNDLE
(services.md §4.1, already served by every chat/2 node) is used for the first time. This is **not** "nothing new on the
wire": step 2 (§2) opens a direct session to the contact for a send that used to go through a mailbox; §7 says what that costs.

## 1. The defect
`chat.Service.attempt` (`internal/v2/chat/service.go`) calls `Dir.Resolve` on every send attempt, and `Dir` is the DHT client
(`node/modules_chat.go chatDir`). Without the DHT (offline bootstrap, DHT down, LAN-only, censored UDP) every attempt fails and is
retried: a message to a contact the node can reach never leaves. Calls, redial and punching already take the address from the
card book (`node/dial.go`, `session/cards.go`); only the chat directory does not. In addition `objects.CardBook.Latest`
(and `Get`, `LatestCards`) never look at a card's expiry, so an expired card can be dialled.

What chat needs from the directory is not the address (the link dials a device ID through `Runtime.Open`, which uses the card
book) but the **device list** (who is a device of the account) and the device's **prekeys/2** (the identity key `ik` for the
envelope seal, the PQXDH bundle for a first message). Both are signed objects with a `not_after`. The device list is already in
the persistent card book (a card carries it); the prekeys are not stored anywhere.

Goal and test target: **the recipient is reachable directly** (a live session, or a card to dial). Delivery to an offline recipient
without the DHT goes through the mailbox hint (`MailDirectory`, kept locally) exactly as before; this task does not change it.

## 2. Resolution order (per send attempt)
`Resolve(account)` of the node's directory (`chat.KnownDir`) becomes, in this order, stopping at the first usable answer:
1. **Known data.** The newest verified device list of the account (card book) and, for a candidate device, a kept verified
   prekeys/2 (§3). Candidates in order: devices with a live main session first, then the device added last (`Device.added`, then
   ID). Usable while the list and the prekeys are unexpired and the device is listed. The first candidate with usable kept
   prekeys is returned (per-device fan-out stays out, services.md 4.4).
2. **The device itself (BUNDLE_GET).** If a candidate has no usable prekeys, or the kept ones are marked *used* and a fresh start is
   needed (§3), or the card's `prekeys_hash` differs from the hash of the kept prekeys (the device rotated them): one BUNDLE_GET to
   that device over the chat service. **Only if the direct connection is allowed** (below). Rate: at most one per device per 5 min.
3. **DHT.** When 1–2 give nothing, the DHT is asked **in the call** (at most one try a minute after a failure). When 1–2 gave an
   answer and a refresh is due (§5), the DHT is asked **in the background** and the send does not wait for it: a DHT that does not
   answer (censored UDP) costs a send nothing. A DHT answer is merged by §4 and updates the card book.

**Direct connection allowed** = the same condition as for a call/redial dial: the node is not in the background-suspended mode,
no proxy is configured (Tor and SOCKS5 force the relay call route), the node's visibility is not Anonymous, and the call route
is not relay-only. When it does not hold, step 2 is **not
attempted**: no connection is opened, no address is revealed; the directory goes to step 3 or returns the error (the send retries
later). A session there already is changes this: the node asks over it (a relayed one too) and opens nothing, because the
contact sees nothing it did not see. Who is answered is the server's rule (services.md §4.4: a direct session, or a
relayed one that was admitted by a pass or opened with one).

A DHT failure after step 1 or 2 succeeded is not an error of the send.

## 3. What is kept (storage schema)
Store namespace `v2/chat/known` (new; no existing record changes, no migration). Key: `'a' ‖ account node ID(32)`. Value: version
byte `1` ‖ JSON of `{checked_at, devices:[{id, prekeys(raw envelope), used}]}` (JSON, not protobuf: a service record of the node
that is never sent; the signed objects inside are the exact envelopes). The state of the current run is **not** stored: `stale`,
the blocked devices of a key mismatch, the time of the last BUNDLE_GET and of the last failed DHT try start empty after a restart,
which at worst costs one more lookup. The signed objects are the
exact envelopes: on load every object is verified again at the current time; an expired, damaged or unknown-version record is
dropped, never trusted (the store keeps it until the next write replaces it). Reads are by key, the only scan is on start,
bounded by the account bound below.
- `checked_at`: the **local** time of the last successful DHT answer for the account (a list that came with a card has no
  check until the first background refresh answers); the 6 h refresh (§5) counts from it, not from the signature. Not signed, never sent.
- `used`: the kept prekeys carry a one-time prekey that a `Start` has consumed. It is persisted, so it survives a restart: the
  same one-time prekey is never put in a second init. A used record still serves `ik`/`spk` for ratchet messages; a new `Start`
  asks for a fresh bundle first (step 2/3), and falls back to the used one only if both are impossible.
- Bounds: **one eviction policy, the card book's** (`session/cards_cap.go`, STORE-1 item 4): accounts of contacts are evicted last
  (the same `protect` predicate), others oldest-`checked_at` first; the ceiling is the card book's ceiling. At most 8 devices per
  account. The directory writes only when `seq`, `used` or the device set changes, or `checked_at` is more than 1 h older than the
  stored one.

## 4. Checks (all paths)
- Every object is `Verify*` at the current time (objects.md §2.2): signature, label, expiry (`not_after` not past by more than
  `ClockSkew`), lifetime bound.
- Prekeys count only if `VouchedBy(newest device list)` and their device is **in** the newest list. The device list of an account is
  replaced only by one with a higher `seq` (equivocation: objects.md §3.2). **No rollback:** an older list or older prekeys from any
  source (DHT, peer, bundle) never replace a newer one.
- A card is used to dial only while unexpired (`not_after` > now − `ClockSkew`) and while its device is in the newest list (§6).
- A bundle must come from the device that signed it (`DeviceID` equals the device asked); its `ik` must equal the kept `ik` of that
  device and its `spk`/`kem` must not be older (compare keys and `*_created`, not the envelope hash: a bundle is a separate object
  with a one-time prekey). A different `ik` is a re-key: accepted only from the DHT (a higher `seq` list vouching the new
  prekeys) or an authenticated Reset, never from a bundle.
- `card.prekeys_hash` (objects.md §3.1) is the hash of the device's current published prekeys/2: a mismatch with the hash of a
  kept **published** object (no one-time prekey) means "rotated": ask the device (step 2) instead of using the kept object. A kept
  bundle carries a one-time prekey and is another object by design, so it is not compared. It is a hint, not trusted data.

## 5. Refresh, refusal, key change (Z2, Z3)
Interfaces (§6): the service reports to the directory what it learned from a send; the directory decides.
- **Refused / NoSession** from `Deliver` (a normal case: the peer lost its state): the account is marked **stale**. Nothing is erased.
  The next resolution tries the DHT first (≤ 1 forced try per account per minute) and, if it does not answer, **still uses the known
  data** until the first successful DHT answer. A stale account also gets a fresh bundle (step 2) for the next `Start`.
- **Key mismatch** at the handshake with the device (`chat.ErrKeyMismatch`, which the node makes of `handshake.ErrDeviceMismatch` — the device
  that answered is not the one asked for — and `handshake.ErrKeyBinding` when it opens the chat stream; an invalid or expired card
  of the peer is **not** a mismatch. Most wrong-device answers surface as a Noise decryption failure, which is not told apart
  from a damaged packet and is therefore not mapped): the kept prekeys of that device are dropped and the account is
  marked stale; no bundle from that device is asked for or trusted until a DHT answer
  for the account arrives (a re-key then goes through the DHT rules of §4).
- **Refresh due:** `now − checked_at > 6 h`: try the DHT (≤ 1/min); failure keeps the data until its own expiry, never past it.
- A higher-`seq` device list that no longer lists the chosen device (from any path) removes the device from the candidates and drops
  its kept prekeys (the card book already stops returning its cards).
- **Residual risk (Z5, accepted):** without a DHT answer, a **revoked device keeps receiving new messages until a newer device list
  arrives by any path, or the list expires (≤ 30 days)**. The refusal/handshake signals do not catch a revoked device that is
  still held by someone, it answers `delivered`. The UI must not promise "after revocation no message arrives". Recorded in
  `docs/security.md`.

## 6. API changes
- `objects.CardBook`: clock (`NewCardBookAt(now func() time.Time)`; default `time.Now`). `Get`, `Latest`, `LatestCards` skip a card
  expired by the §4 rule. The **device list's** own expiry is not applied to cards (a list lives up to 30 days, a card ≤ 7 days;
  applying it would cut every redial of a node that was offline; the chat directory applies it itself). `session.CardBook`
  gets `OpenCardBookAt(kv, now)` and passes it; the node uses its corrected clock.
- `chat.Directory` stays `Resolve`; the optional `chat.Reporter` (`Report(account, device [32]byte, r Reason)`, reasons
  `ReasonRefused`, `ReasonKeyMismatch`, `ReasonStarted`) is implemented by `KnownDir` and called by `Service` after `Deliver`
  (status or error) and after a successful `Start`. Directories without it keep working.
- `chat.Link` stays `Deliver`; the optional `chat.BundleLink` (`Bundle(ctx, device) (raw []byte, err error)`) is implemented by
  `StreamLink` (one BUNDLE_GET stream, timeout `BundleGetTimeout`).
- `chat.KnownDir` (new) is built by the node over the DHT client, the card book, the link and the allowed-direct predicate; it is the
  directory of chat/2 **and** files/2 (`OpenFiles` takes `Resolved.Cards`, filled from the book for the listed devices).
- Locking: `KnownDir` has its own mutex over its maps; it never calls the book, the link, the DHT or the store while holding it
  (copy out, release, call, lock to merge). `Service.mu` is never held across a `Resolve` (as now).

## 7. Security review
| Threat | Handling |
|---|---|
| Forged card / device list / prekeys | Every object signature-verified; prekeys only if the list vouches; list only by higher `seq` signed by the account key. Nothing is trusted because it came from a "known" place. |
| Stale card dials a dead or attacker-held address | Expired card never dialled (§4/§6); the handshake still authenticates the device key, so a wrong address cannot become a wrong peer. |
| Rollback to an older list/prekeys (a revoked device again listed) | `seq` rule, no replacement by older from any source; kept objects re-verified on load. |
| Revoked device still addressed | Not in newest list → not chosen. Without a DHT the window is up to the list's `not_after` (≤ 30 d): **accepted residual risk (§5, security.md)**. |
| Silent re-key of a contact (MITM through BUNDLE) | A bundle with another `ik` than the kept one is refused (§4). The account is pinned by the node ID from the link (a hash of the key); what is trusted on first use is the device `ik`, as on the DHT path. |
| Metadata leak | DHT lookups reveal whom you write to; the known-data path makes none. **New:** step 2 opens a direct session to the contact for a send, which shows your address to the contact and to the network on the path (before, the message went through a mailbox). Hence step 2 only where the node already allows direct dials (§2), never in anonymous/proxy/relay-only/background-suspended modes. |
| Oracle "does this node have the account" | Step 2 talks only to a device the node already holds a card of or a session with; an unknown account causes no connection. The answer timing is the contact's own. |
| DoS: forced DHT refresh / BUNDLE_GET | Forced refresh ≤ 1/min/account; BUNDLE_GET ≤ 1/5 min/device (this limits **our** load on the contact; the server's 2/min per session is its own limit and new sessions are free to an attacker — an existing property of `chat/server.go`, not changed here); kept data bounded (§3); KV written only on change. |
| One-time prekey reuse | `used` is persisted; a new `Start` takes a fresh bundle or, if impossible, the receiver refuses and the §5 stale path runs. |
| Clock manipulation to revive an expired card | `ClockSkew` (60 s) is the only grace; the node clock is its own trust root. A badly wrong clock makes cards look expired: dials then fail with "no card", never reach a wrong peer. |

## 8. Tests (written red first)
R1 two real nodes with exchanged cards, a live session and the DHT off: a message is delivered (node level; red now). R2 expired
card → not dialled (`objects`, `session`, `node` dial/redial/keeper, `protect` unaffected, default clock keeps the old tests green);
expiry on the boundary. R3 device removed by a higher-`seq` list → not addressed. R4 older list/prekeys after a newer one →
ignored. R5 bundle with another `ik` → refused. R6 BUNDLE_GET rate limit, bound of kept data. R7 DHT answer replaces known data and
updates the book; written only on change. R8 Refused/NoSession → stale, known data still used when the DHT fails, dropped on
key mismatch. R9 a failing DHT after known data does not fail the send. R10 restart: kept objects survive and are re-verified,
an expired one is dropped, **the `used` flag survives**. R11 step 2 not attempted in anonymous mode / background suspended /
relay-only / via relay: no dial, no bundle, DHT or error. R12 `checked_at` (6 h) counts from the local check, not the signature.
R13 `prekeys_hash` mismatch → fresh bundle. R14 files/2 `OpenFiles` with the DHT off. R15 race over chat/node/session.
Mutations: remove step 1; remove the expiry check in `Latest`; remove the `seq` rule; remove the `ik` equality; remove the
stale marking; remove `VouchedBy`; remove "device in the list"; remove the `used` flag; remove the direct-allowed condition.

## 9. Not in this task
Per-device fan-out (services.md 4.4); the card book's ceiling and eviction (done in STORE-1 item 4, reused here); mailbox
addressing for an offline recipient.
