# Addressing a chat recipient without the DHT (CHAT-ADDR-1)

Status: draft for CHAT-ADDR-1. Class A (trust inputs of a send: stale/forged address data, rollback, metadata, resource limits).
Local behaviour of the node: **no frame, no field, no wire number changes.** The client side of BUNDLE_GET/BUNDLE
(services.md §4.1, already served by every chat/2 node) is used for the first time; nothing new is visible to a peer except one
BUNDLE_GET a peer is already allowed to receive (2 per minute per session).

## 1. The defect
`chat.Service.attempt` (`internal/v2/chat/service.go`) calls `Dir.Resolve` on every send attempt, and `Dir` is the DHT client
(`node/modules_chat.go chatDir`). Without the DHT (offline bootstrap, DHT down, LAN-only, censored UDP) every attempt fails and is
retried: a message to a contact the node knows and could reach never leaves. Calls, redial and punching already take the address
from the card book (`node/dial.go`, `session/cards.go`); only the chat directory does not. In addition `objects.CardBook.Latest`
(and `Get`, `LatestCards`) never look at a card's expiry, so an expired card can be dialled.

What chat needs from the directory is not the address (the link dials a device ID through `Runtime.Open`, which uses the card
book) but the **device list** (who is a device of the account, choose one) and the device's **prekeys/2** (the identity key `ik`
for the envelope seal, and the PQXDH bundle for a first message). Both are signed objects with a `not_after`.

## 2. Resolution order (per send attempt)
`Resolve(account)` of the node's directory becomes, in this order, and stops at the first usable answer:
1. **Known data.** The newest verified device list of the account (card book, or the last DHT answer) and, for the chosen device,
   a verified prekeys/2 object kept by the directory (§3). Usable while every object is unexpired and the device is listed.
   "Live session" counts here: a device with a live main session needs no address lookup at all; if prekeys are missing,
   step 2.
2. **The device itself.** If a live session or an unexpired card of a listed device exists but no usable prekeys are held: one
   BUNDLE_GET to that device over the chat service; the answer is a prekeys/2 object, verified (§4) and kept. Rate: at most one
   per device per 5 min (the server allows 2 per minute per session).
3. **DHT.** Only when 1 and 2 give nothing, or when a forced refresh is due (§5). A DHT answer replaces the known data if it is
   not older (§4 rollback rule), and the device list goes to the card book.

A DHT failure after step 1 or 2 succeeded is not an error of the send.

## 3. What is kept
Per account: the newest device list (raw envelope), and per device the newest prekeys/2 (raw envelope). Store: the chat
namespace, written through `store.KV` like the card book (AD13); at most 256 accounts and 8 devices per account (oldest
use evicted first, **contacts never**; the contact set is the node's own). On load every object is verified again at the current
time; an expired or damaged record is dropped, never trusted. A one-time prekey in the bundle is consumed by the first PQXDH
message; a kept bundle is used for at most **one** `Start` (then step 2 or 3 gets a fresh one), a kept `ik`/`spk` serves
ratchet messages without a bundle.

## 4. Checks (all paths)
- Every object is `Verify*` at the current time (objects.md §2.2): signature, label, expiry (`not_after` must not be past by
  more than `ClockSkew`), lifetime bound.
- Prekeys count only if `VouchedBy(newest device list)`; the device list of an account is replaced only by one with a higher
  `seq` (or the equivocation rule of objects.md §3.2). **No rollback:** an older list or older prekeys from any source (DHT, peer,
  bundle) never replace a newer one.
- A card is used to dial only while unexpired by the same rule as `Verify` (`not_after` > now − `ClockSkew`) and while its
  device is in the newest device list. `CardBook.Latest/Get/LatestCards` apply this with a clock (§6).
- A bundle must come from the device that signed it (`DeviceID` equals the device asked) and its `ik` must equal the kept `ik`
  of that device if one is kept (an `ik` change is a re-key: only through step 3 or an authenticated Reset, never silently).

## 5. Forcing the DHT (revocation, rotation)
Known data must not keep a removed or re-keyed device alive. The directory forces step 3 (and drops the kept objects of the account
first) when: the link answers `StatusNoSession` or `StatusRefused`; a handshake to the device fails with a key mismatch; the kept
device list is older than 6 h and the DHT answers (a failed refresh keeps using the data until its own expiry, but never past it);
a card update for the account arrives with a higher device-list `seq` that no longer lists the chosen device (the book already
drops its cards; the directory drops the kept objects). A forced refresh is at most one per account per minute.

## 6. API change (objects)
`objects.CardBook` gets a clock (`NewCardBookAt(now func() time.Time)`; the default is `time.Now`, tests set it). `live` also
rejects a card whose envelope is expired by the §4 rule and a card whose account device list is itself expired (it no longer
proves the device is not revoked). `session.CardBook` passes its clock. No stored record changes.

## 7. Security review
| Threat | Handling |
|---|---|
| Forged card / device list / prekeys | Every object signature-verified; prekeys only if the list vouches; list only by higher `seq` signed by the account key. Nothing is trusted because it came from a "known" place. |
| Stale card dials a dead or attacker-held address | Expired card never dialled (§4/§6); the handshake still authenticates the device key, so a wrong address cannot become a wrong peer. |
| Rollback to an older list/prekeys (a revoked device again listed) | `seq` rule, no replacement by older from any source; kept objects re-verified on load. |
| Revoked device still addressed | Not in newest list → not chosen; §5 forces the DHT on the first sign (refusal, no session, higher-`seq` list). A list that was never learned cannot be acted on: the window is the 6 h refresh, bounded by the list's own `not_after`. |
| Silent re-key of a contact (MITM through BUNDLE) | A bundle with another `ik` than the kept one is refused (§4); re-key only through the DHT/Reset. First contact is trust-on-first-use of the vouched device list, the same as the DHT path. |
| Metadata leak (DHT lookups reveal who you write to, when) | Less, not more: the known-data path makes no DHT query. BUNDLE_GET goes only to a device the node already talks to or holds a card of; no third party sees it. |
| DoS: forced DHT refresh / BUNDLE_GET flood | Forced refresh ≤ 1/min/account; BUNDLE_GET ≤ 1/5 min/device (server limit 2/min/session); kept data bounded (256 accounts × 8 devices); lookups already batched per account and Tick. |
| Exhausting one-time prekeys of a contact | A kept bundle is used for one `Start` only; BUNDLE_GET is rate-limited on both sides. |
| Clock manipulation to revive an expired card | `ClockSkew` (60 s) is the only grace; the node clock is its own trust root, as for every object. |

## 8. Tests (to write red first)
R1 two nodes with exchanged cards and the DHT off: a message is delivered (red now). R2 expired card → not dialled; expiry on
the boundary (`not_after` = now − `ClockSkew` ± 1 s). R3 device removed by a higher-`seq` list → no delivery to it, DHT forced.
R4 older list/prekeys offered after a newer one → ignored. R5 bundle with another `ik` → refused. R6 BUNDLE_GET rate limit and
bound of kept data. R7 DHT answer replaces known data and updates the book. R8 `StatusNoSession` drops known data and forces the
DHT. R9 a failing DHT after known data does not fail the send. R10 restart: kept objects survive and are re-verified; an expired
one is dropped. Mutations: remove step 1; remove the expiry check in `live`; remove the `seq` rule; remove the `ik` equality;
remove the forced refresh.

## 9. Not in this task
Per-device fan-out (services.md 4.4); the card book's size ceiling and eviction (STORE-1 item 4); mailbox addressing.
