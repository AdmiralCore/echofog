# L3 services

Each service is versioned on its own ([versioning.md](versioning.md) §3.4). A service is used by
opening a stream with `OPEN{service, version}` ([wire.md](wire.md) §6.3); its frame types start at
`0x40` and are listed with their maximum payload sizes in [registries.md](registries.md) §4 (the
"Max" columns below are the same values).

## 1. Common rules

- Service frame payloads are canonical protobuf messages (L4 rules), one message per frame, unless a
  section gives a byte layout.
- Requests that expect an answer carry `uint64 req = 1`; the answer echoes it. Many requests may share
  one stream; answers may come out of order.
- Each service lists its timeouts. A request that times out is abandoned; the stream stays usable.
- A `(service, version)` selected in the handshake may be opened by either side. A side without a
  handler for it answers `UNSUPPORTED{service, 0, 0}`; UNSUPPORTED ends the stream with a FIN, never a
  reset ([wire.md](wire.md) §6.3).
- A frame longer than its type's maximum ends the stream with `CLOSE{frame-too-large}`.
- Errors end a stream with `CLOSE{code}`; service-specific codes are `0x100 + n` and listed per
  service. Malformed frames of a known type MAY raise the peer's abuse score; unknown types, unknown
  fields and UNSUPPORTED never do.
- Every limit below is per session unless stated; nodes also apply the same limits per network
  diversity unit (IPv4 /24, IPv6 /32; [dht.md](dht.md) §1) with a factor of 3, and per authenticated
  node ID per day where stated, so new sessions do not reset quotas. The factor of 3 is part of the
  **rate** limits too, not only of the stored-data quotas: a message charged against a diversity
  unit costs three times its unit price, so a new session cannot multiply the rate one unit may use.
- Text forms: `dht/2`, `pex/2`, `chat/2`, `mailbox/2`, `relay/2`, `exit/2`, `files/2`, `call/2`, `cluster/2` ([cluster.md](cluster.md)).

## 2. dht/2 (service 1)

Carries the DHT of [dht.md](dht.md). One long-lived bidirectional stream per session is enough.

| Type | Frame | Body | Max |
|---|---|---|---|
| 0x40 | FIND_NODE | `{ uint64 req = 1; bytes target = 2; }` (32 bytes) | 64 |
| 0x41 | NODES | `{ uint64 req = 1; repeated bytes cards = 2; }` ≤ 20 signed cards | 65536 |
| 0x42 | FIND_VALUE | `{ uint64 req = 1; bytes key = 2; }` | 64 |
| 0x43 | VALUE | `{ uint64 req = 1; bytes record = 2; repeated bytes cards = 3; }` record or closer cards | 65536 |
| 0x44 | STORE | `{ uint64 req = 1; bytes record = 2; }` | 24576 |
| 0x45 | STORED | `{ uint64 req = 1; uint32 status = 2; }` 0 stored, 1 stale (lower seq), 2 refused, 3 quota, 4 invalid | 32 |
| 0x46 | ERROR | `{ uint64 req = 1; uint32 code = 2; }` | 32 |

- 0-RTT safe: FIND_NODE and FIND_VALUE ([handshake.md](handshake.md) §10).
- Timeout 2 s per request. Rate: 20 requests/s per session (burst 60); STORE quotas in
  [dht.md](dht.md) §3.
- Codes: 0x100 `bad-record`, 0x101 `wrong-key`.
- Later: Negentropy-style set reconciliation for replica repair.

## 3. pex/2 (service 2)

Peer exchange of **signed public cards only**.

| Type | Frame | Body | Max |
|---|---|---|---|
| 0x40 | GET | `{ uint64 req = 1; uint32 max = 2; uint32 want_flags = 3; uint32 want_role = 4; string region = 5; bool release = 6; }` | 64 |
| 0x41 | CARDS | `{ uint64 req = 1; repeated bytes cards = 2; bytes release = 3; }` ≤ 16 cards, optional release manifest | 98304 |

- `want_flags` uses the card flag bits ([registries.md](registries.md) §11): for example `exit` asks for
  exit cards (this replaces v1's `TypeExitDirectory`), `relay` for relays. `region` filters exits.
  `release = true` asks a server for the latest release manifest it holds.
- The answering node returns only public-scope cards it verified, that are not `unlisted`, and whose
  node it reached at an address of that card in a working session within 24 hours. It never includes
  cards of the asking node. Its own card comes first.
- Lazy PEX (V2): a node sends GET only when it has fewer than 8 working peers or no relay, after a
  `uniform(1, 10)` s delay from session start, at most once per 30 s per session. An answering node
  enforces 1 GET per 30 s per session (burst 2).
- A received card is only a *candidate*: it enters the peer store's "new" table, separate from the
  "tried" table of nodes reached at least once; dial selection prefers "tried" (as Bitcoin's addrman).
  A card never yet reached is not a guard candidate.
- 0-RTT safe: GET. Timeout 4 s.

## 4. chat/2 (service 3)

Personal end-to-end messages. The key agreement and ratchet keep the constructions of v1's PQXDH and
Double Ratchet; v2 renames their labels into the `echofog/chat2/*` scheme (Decision D13, revised) and
changes how messages are carried.

### 4.0 Key schedule labels

| Step | v2 label (replaces) | Construction |
|---|---|---|
| PQXDH session key | `echofog/chat2/pqxdh` (`FOG_PQXDH_X25519_SHA-256_ML-KEM-768_V1`) | `SK = HKDF-SHA256(ikm = 0xFF×32 ‖ DH1 ‖ DH2 ‖ DH3 [‖ DH4] ‖ SS, salt = 32 zero bytes, info = "echofog/chat2/pqxdh" ‖ KEM key ID(32) ‖ SHA-256(KEM ciphertext)(32), L = 32)` |
| initial chains | `echofog/chat2/ratchet-init` (`FOG_RATCHET_INIT_V2`) | as v1, HKDF-SHA256 from `SK` with this info |
| root KDF | `echofog/chat2/ratchet-root` (`FOG_RATCHET_ROOT_V2`) | as v1, HKDF-SHA256 of the DH output with salt = root key and this info |
| chain KDF | (unchanged) | `MK = HMAC-SHA256(CK, 0x01)`, `CK' = HMAC-SHA256(CK, 0x02)` |
| message AEAD | (unchanged) | XChaCha20-Poly1305 with `MK`, random 24-byte nonce, AD = session AD ‖ header |

The local storage key (L6) is renamed the same way: `echofog/storage2/key` replaces
`FOG_STORAGE_KEY_V1`. A vector for the PQXDH session key is in [vectors/kdf.json](vectors/kdf.json).

### 4.1 Frames

| Type | Frame | Body | Max |
|---|---|---|---|
| 0x40 | DELIVER | `{ uint64 req = 1; bytes envelope = 2; }` a `SealedEnvelope` ≤ 61440 bytes | 61504 |
| 0x41 | DELIVERED | `{ uint64 req = 1; uint32 status = 2; }` 0 ok, 1 duplicate (also ok), 2 retired (never sent, see below), 3 too-large, 4 refused | 32 |
| 0x42 | BUNDLE_GET | `{ uint64 req = 1; }` | 16 |
| 0x43 | BUNDLE | `{ uint64 req = 1; bytes prekeys = 2; }` a `prekeys/2` object with one fresh one-time prekey | 8256 |

Timeouts: DELIVER 15 s, BUNDLE_GET 5 s.

**One refusal.** A receiver answers every envelope it does not accept with `refused` (4): a bad
envelope, an unknown or unbound sender device, a failed decryption, a failed lookup, or a message
from a device it has no session with. The answer does not say which check failed. So a sender cannot
learn from DELIVERED whether the recipient has a session with it (the earlier `no-session` status 2
told it). A v2 node never sends status 2. A sender that gets 2 from an older node drops its ratchet
envelope and starts again with a fresh PQXDH init, as the sender code does.

### 4.2 Sealed sender

```
message SealedEnvelope {
  bytes to = 1;           // recipient node ID (32)
  bytes eph = 2;          // X25519 ephemeral public key (32)
  bytes box = 3;          // ChaCha20-Poly1305(k, nonce 0^12, aad = to ‖ eph, Inner)
}
k = HKDF-SHA256(ikm = X25519(eph_sk, IK_recipient), salt = empty,
                info = "echofog/chat2/seal" ‖ eph(32) ‖ IK_recipient(32), L = 32)

message Inner {
  bytes  sender = 1;      // akey of the sender's account key (its node ID is SHA-256 of it)
  bytes  device = 6;      // akey of the sending device key; the sender's device list must list it
  bytes  id = 2;          // 16-byte message ID
  uint64 time = 3;
  oneof body {
    bytes pqxdh_init = 4; // X3DHInit (v1 message, with KEM fields), first message of a session
    bytes ratchet = 5;    // SecureMessage (v1 message)
  }
}
```

`IK_recipient` is `ik` from the recipient's `prekeys/2`. Relays and mailboxes see only `to`, the
ephemeral key and the size (K7). The receiver checks that `sender` matches the identity bound by the
PQXDH init or by the ratchet session; a mismatch drops the message.

### 4.3 Plaintext

The ratchet plaintext is v1's `PersonalMessageProto` with two new fields:

- `Control control = 11` — knock, reset, read receipt and delivery receipt become typed fields instead
  of text prefixes (`fogknock1:`, `fogreset1:`, `fogack1:` are retired; K3);
- `bytes pad = 15` — the serialised plaintext is padded to the next of 256, 1024, 4096, 16384 or 57344
  bytes (K7). A message that would exceed 57344 bytes is sent as a file (files/2). With ratchet,
  init and envelope overheads, every envelope fits in 61440 bytes and so in one mailbox item.

### 4.4 Rules

- **Sender.** In this section a *sender* is an **authenticated** sender: either the authenticated
  peer of the session the envelope arrived on, or a sender whose envelope decrypted and
  authenticated under a ratchet or an init it proved to hold. The sealed `Inner.sender` and
  `Inner.device` fields name a sender; they never authenticate one. Refusals of envelopes from an
  unauthenticated sender are kept in one bounded refusal table per named device, shared by every
  refusal path; they never start a fresh PQXDH session, never replace the current or the previous
  session, and never produce a `Reset`. A `reset` control is honoured only when it arrives inside a
  message that opened; a v2 node sends no `Reset` in response to an unauthenticated refusal.
- Replays and undecryptable duplicates are dropped silently; a decryption failure never deletes a
  session or triggers a reset (K8). If three distinct messages from one authenticated sender fail
  within 10 minutes, the receiver fetches the sender's prekeys and starts a fresh PQXDH session
  itself; the old session is kept 7 days for late messages.
- Every v2 bundle has a KEM prekey and every init MUST use it; a classic X3DH init is refused (no
  downgrade window; audit P1). The label `FOG_X3DH_V2` is therefore retired in v2.
- DELIVER: 20/s per session. BUNDLE_GET: 2 per minute per session, direct sessions only.
- Delivery when the recipient is offline: mailbox/2 (§5).
- Later: SPQR (`spqr`), encrypted ratchet headers (`sealed-header`), per-device fan-out, MLS groups
  (`mls`). Group logs keep travelling inside chat/2 plaintexts as in v1.

## 5. mailbox/2 (service 4)

Store-and-forward with two hops: the sender's **forwarding relay** F is not the recipient's
**mailbox relay** M. F learns the sender and M; M learns F and a queue ID; neither learns both ends
(K7, K9).

### 5.1 Frames

| Type | Frame | Body | Max |
|---|---|---|---|
| 0x40 | QUEUE_CREATE | `{ uint64 req = 1; bytes queue = 2; bytes auth_key = 3; uint32 ttl = 4; bool public = 5; uint32 pow_bits = 6; }` | 128 |
| 0x41 | QUEUE_OK | `{ uint64 req = 1; uint64 expires = 2; }` | 32 |
| 0x42 | DEPOSIT | `{ uint64 req = 1; bytes queue = 2; bytes blob = 3; uint64 pow = 4; }` blob ≤ 65536 | 65664 |
| 0x43 | DEPOSITED | `{ uint64 req = 1; uint32 status = 2; bytes item = 3; }` 0 stored, 1 unknown-queue, 2 full, 3 too-large, 4 refused, 5 relay-unreachable, 6 pow-required | 48 |
| 0x44 | FETCH | `{ uint64 req = 1; bytes queue = 2; bytes after = 3; uint32 max = 4; uint32 wait = 5; bytes auth = 6; }` | 160 |
| 0x45 | ITEMS | `{ uint64 req = 1; repeated Item items = 2; bool more = 3; }`, `Item { bytes id = 1; bytes blob = 2; uint64 stored = 3; }` | 1048576 |
| 0x46 | ACK | `{ uint64 req = 1; bytes queue = 2; repeated bytes ids = 3; bytes auth = 4; }` ≤ 100 IDs | 2048 |
| 0x47 | FORWARD | `{ uint64 req = 1; bytes relay = 2; bytes relay_card = 3; bytes sealed = 4; }` | 73728 |
| 0x48 | ERROR | `{ uint64 req = 1; uint32 code = 2; }` | 32 |

Timeouts: QUEUE_CREATE 10 s, DEPOSIT 10 s, FORWARD 20 s, FETCH `wait` + 5 s, ACK 10 s.

**Refusals (AD20).** An **external sender** is one whose identity the relay cannot authenticate: a
first contact depositing into a public queue, or a sender hidden behind a forwarding relay. To an
external sender, "no such queue", "queue full" and "queue policy" are one and the same answer:
`DEPOSITED{status = 4}` (`refused`), with the same timing. The other values are reserved for such a
sender: a relay MUST NOT send 1, 2, 5 or 6 to one, and a sender that receives one treats it as 4
`refused`. Status 3 (`too-large`) may be sent because the sender already knows the size of its own
blob. Inside an authenticated path the values keep their meaning. A proof of work below the threshold
is `ERROR{0x100 pow-invalid}` only on an authenticated path; an external sender gets the same
`refused`.

| Condition | Wire status | External sender sees |
|---|---|---|
| stored | 0 `stored` | 0 |
| no such queue | 1 `unknown-queue` | 4 `refused` |
| queue full or over quota | 2 `full` | 4 `refused` |
| blob over the limit | 3 `too-large` | 3 |
| policy or bad queue auth | 4 `refused` | 4 `refused` |
| proof of work below the threshold | `ERROR{0x100 pow-invalid}` | 4 `refused` |
| forwarding relay cannot reach the mailbox relay | 5 `relay-unreachable` | 4 `refused` |
| proof of work required but absent | 6 `pow-required` | 4 `refused` |

### 5.2 Queues

- The recipient creates queues on its mailbox relays: random 16-byte `queue`, an Ed25519 `auth_key`
  per queue, `ttl` ≤ 30 days. Contacts learn `(M, queue)` inside end-to-end messages; a `public` queue
  is advertised in the `mailbox-hint/2` object for first contact.
- Queues rotate: a new private queue every `uniform(20, 28)` hours, announced to contacts; the old one
  is kept until drained plus 7 days.
- `auth` of FETCH and ACK: Ed25519 signature by the queue's `auth_key` over
  `"echofog/mailbox2/fetch-auth" ‖ sid(16) ‖ u8(op: 1 FETCH, 2 ACK) ‖ queue(16) ‖ u64(req)`. It is
  bound to the session, so it cannot be replayed elsewhere.
- **Public queues** accept a deposit only with proof of work:
  `SHA-256("echofog/mailbox2/pow" ‖ queue(16) ‖ SHA-256(blob) ‖ u64(pow))` with at least `pow_bits`
  leading zero bits (default 20, at most 26; the hint shows it). The sender computes it; M checks it.
  **Decision D34:** proof of work is the only first-contact gate at launch; payment and rendezvous
  tokens are added later.
  A public queue holds at most 100 items and 2 MiB, separate from private queues, so a flood of first
  contacts never blocks contacts' mail.
- **Deduplication.** A direct `DEPOSIT` is deduplicated by the envelope: the relay keeps a key over
  `queue` and `SHA-256(blob)` (equivalently the PoW tuple, since `pow` commits to both) for the
  item's lifetime. A repeat of the same blob with the same valid work is answered `stored` and adds
  no second item. One proof of work therefore buys at most one queue slot.

### 5.3 Delivery

1. The sender picks F (any relay it trusts, normally one of its own guards or servers) and sends
   `FORWARD{relay = M, sealed}`.
   ```
   sealed = eph(32) ‖ ChaCha20-Poly1305(k, nonce 0^12, aad = eph, DEPOSIT body)
   k      = HKDF-SHA256(ikm = X25519(eph_sk, hs_M), salt = empty,
                        info = "echofog/mailbox2/forward" ‖ eph(32) ‖ hs_M(32), L = 32)
   ```
   `hs_M` is M's handshake static key from M's card. F cannot read the queue ID.
2. F reaches M over an existing session, or dials M only with a card it verified itself (from the DHT
   or its own contacts). A `relay_card` supplied by the sender is used only if it is signed by `relay`,
   and F never dials private, loopback, link-local or reserved addresses from it; F makes at most 10
   new dials per minute for one sender session. F opens mailbox/2 on its session with M and sends the
   same `FORWARD`. M recognises `relay = self`, opens `sealed`, and stores the deposit. The result flows
   back as `DEPOSITED` through F. M applies the external-sender rule of §5.1 to a forwarded deposit.
   F returns 0 (`stored`) and 3 (`too-large`) unchanged and maps 1, 2, 5 and 6 to 4 (`refused`),
   including F's own `relay-unreachable` (5). An external sender therefore sees the same `refused` for
   no queue, full, policy, a relay it cannot reach and a missing proof of work.
3. M keeps `SHA-256(sealed)` for 7 days; a repeated `sealed` is answered `stored` without storing a
   second copy (replays by F or an on-path party add nothing).
4. The recipient fetches with `FETCH` (long-poll: `wait` ≤ 60 s) and deletes with `ACK` only after it
   has processed the items. Unacknowledged items stay until their 7-day expiry (K9: v1 deleted on push
   without a receipt). The receiver's local `holdFor` of at most 1 hour bounds one delivery attempt
   only; it is **not** the item lifetime. An item that the handler did not process (a transient
   failure) is not ACKed and stays for a later attempt until the 7-day expiry; only processed items
   are deleted.
5. One hop only: M never forwards a deposit further. There is no random walk (K9).

### 5.4 Limits

- Per private queue 500 items and 10 MiB; per item 64 KiB; M holds queues only for nodes seen within
  30 days; 100 MiB and 100 000 items in total by default.
- Quotas count the **node ID** that hands the deposit to M (F) and its diversity unit, **per day**:
  5000 items and 50 MiB per F node ID, 3 times that per diversity unit. At F, the same per day for each
  sender node ID. A new session or a new handshake does not reset a quota. A large F shares its quota
  among its users; F applies its own per-sender quotas so that one sender cannot exhaust it.
- Codes: 0x100 `pow-invalid`.
- Later: paid or token-gated deposits (rendezvous tokens, relay payment) in addition to proof of work,
  push notifications.

## 6. relay/2 (service 5)

Circuits through a relay R between two nodes A and B that are both connected to R. Inside the circuit
A and B run their own end-to-end handshake (XK, A holds B's card), so R carries only sealed records
([wire.md](wire.md) §8.4).

### 6.1 Frames

| Type | Frame | Direction | Body | Max |
|---|---|---|---|---|
| 0x40 | CONNECT | A → R | `{ uint64 req = 1; bytes target = 2; uint32 mode = 3; bytes token = 4; uint32 target_kind = 5; bool want_addr = 6; }` | 256 |
| 0x41 | INCOMING | R → B | `{ uint64 cid = 1; bytes source = 2; uint32 mode = 3; bytes target = 4; bool want_addr = 5; }` | 128 |
| 0x42 | ACCEPT | B → R | `{ uint64 cid = 1; bool want_addr = 2; }` | 32 |
| 0x43 | REFUSE | B → R | `{ uint64 cid = 1; }` | 16 |
| 0x44 | CONNECTED | R → A | `{ uint64 req = 1; uint64 cid = 2; bytes target = 3; }` | 64 |
| 0x45 | REFUSED | R → A | `{ uint64 req = 1; bytes target = 2; uint32 reason = 3; }` | 64 |
| 0x46 | REGISTER | B → R | `{ uint64 req = 1; repeated bytes ids = 2; uint32 day = 3; }` ≤ 256 IDs | 8320 |
| 0x47 | REGISTERED | R → B | `{ uint64 req = 1; uint32 count = 2; }` | 32 |
| 0x48 | PEER_ADDR | R → A, B | `{ uint64 cid = 1; bytes addr = 2; }` family(1) ‖ ip ‖ port(2) | 32 |

Timeouts: CONNECT 8 s, REGISTER 5 s.

### 6.2 Circuits

- `mode`: 1 stream circuit, 2 datagram circuit, 3 signal circuit (a stream circuit limited to 64 KiB
  and 2 minutes, for coordinating hole punching).
- **One circuit ID.** R chooses a random 64-bit `cid`, unique at R for 24 hours, and sends the same
  value to both ends (INCOMING and CONNECTED). Both use it for the channel binding
  ([handshake.md](handshake.md) §3.2) and in `RELAY_DGRAM`.
- `source` is the node ID R authenticated on its session with A. B does not rely on it for security:
  the end-to-end handshake inside authenticates A (K8: v1 accepted an unsigned "source" and let any
  neighbour hijack routes).
- After CONNECTED and ACCEPT, the two relay streams are spliced: R copies bytes, nothing else. The
  bytes are records ([wire.md](wire.md) §8.4): kind-0 records carry `HS_HELLO` and the handshake, then
  everything is sealed.
- Datagram circuits: `RELAY_DGRAM{cid, payload}` datagrams; R forwards the payload (a `SEALED`
  datagram) unchanged to the other end.
- `token` is reserved for paid relaying; v2 relays ignore it.

### 6.3 Targets and the presence oracle

- `target_kind = 0`: `target` is a node ID. R serves it only for nodes connected to R whose card is
  not `unlisted`.
- `target_kind = 1`: `target` is a **rendezvous ID**. Hidden and unlisted nodes register at their relays
  only rendezvous IDs, never their node ID:
  `rid = HMAC-SHA256(S_c, "echofog/relay2/rendezvous" ‖ u32(day))`, one per contact, where `S_c` is the
  contact's personal pass secret ([handshake.md](handshake.md) §5) and `day = floor(unix / 86400)`.
  A contact computes the same value; nobody else can. Registrations are renewed daily (for the current
  and the next day).
- **Uniform refusals.** Whether the target is unknown, unreachable, refuses (REFUSE), or is blocked by
  policy, R answers `REFUSED{reason = 1 unavailable}` after `uniform(1, 4)` s from the CONNECT. The only
  other reason is 2 `limit`, about the requester's own limits. A prober learns nothing about a target
  it cannot already name with a rendezvous ID.

### 6.4 Hole punching

Hole punching turns a relayed session into one with a direct noise3 path. It is allowed only where
noise3 is allowed (same country, Decision D21) and needs feature `path-migration`.

1. A asks for addresses with `CONNECT{want_addr = true}`; B agrees with `ACCEPT{want_addr = true}`. Only
   then does R send `PEER_ADDR` with each end's observed public address to the other.
2. Inside the end-to-end session, A (the session initiator) sends `PUNCH_OFFER{addrs, nonce}`; B
   answers with its own `PUNCH_OFFER` with the same nonce. Each side accepts at most 4 targets from the
   other, and only addresses whose IP equals the IP in `PEER_ADDR` or appears in the peer's card;
   private (LAN) addresses only if both `PEER_ADDR` IPs are equal. Nothing else is ever a target (V4).
3. A measures the session RTT with PING, sends `PUNCH_SYNC{nonce}`, and starts after RTT/2; B starts on
   receipt of PUNCH_SYNC.
4. A, the noise3 initiator, sends fresh Init datagrams (wire.md §2.4) to each target using the noise3
   key of B's peer card. B sends 3–6 junk datagrams of `uniform(32, 256)` bytes, `uniform(10, 40)` ms
   apart, to each of A's targets to open its NAT mapping, and accepts A's Inits on its noise3 listener.
   A sends at most 24 datagrams per attempt.
5. The first noise3 flow that completes its inner QUIC handshake becomes a carrier; A sends `PATH_BIND`
   on its stream 0 ([wire.md](wire.md) §8.2). No new Noise handshake is needed.
6. Each attempt has 5 s; at most 2 attempts, then the session stays relayed and may try again after
   `uniform(90, 150)` s. PUNCH_OFFER at most once per 30 s per session.
7. Symmetric NATs (birthday-style punching with many ports) use the feature `birthday-punch`, §6.4.1.
   Without it, or when it is not chosen, the steps above are the whole algorithm.

#### 6.4.1 Birthday punching (feature `birthday-punch`)

A symmetric NAT (endpoint-dependent mapping) gives every destination a different external port, so
the address in `PEER_ADDR` is not the one a packet to the peer leaves from, and steps 3–4 fail.
Birthday punching lets the symmetric side open many sockets (each gets its own external port) while
the other side sends cheap datagrams across many ports of the symmetric side's IP; with enough of
each, one datagram lands on an open mapping. It runs inside the same end-to-end session and the same
step 1–2 frames; only the addition below is new.

**Offer fields.** `PunchOffer` ([registries.md](registries.md) §4) gains these fields. They are
additive: a peer that does not know them ignores them, and a peer that sends none is treated as
`nat = cone` with no range, so nobody sprays at it and it is never chosen as a birthday partner.

| Field | Meaning |
|---|---|
| `nat = 3` | 1 cone, 2 symmetric, 3 unknown; 0 or absent = not stated (counts as cone). The class comes from OBSERVED_ADDR ([wire.md](wire.md) §7.2); there is no STUN |
| `port_lo = 4`, `port_hi = 5` | the lowest and highest external port seen for the sender's noise3 socket, in 1024..65535; 0 when unknown or wider than 8000. Meaningful for `nat = 2` only |
| `samples = 6` | how many observations the range rests on |
| `mode = 7` | the mode the sender will run: 0 ordinary (steps 3–4), 1 dial, 2 spray, 3 mutual, 4 none |

**Mode choice.** Each side computes the mode from its own class and the peer's offer, with the same
function, and states it in `mode`. A range is *narrow* when `1024 ≤ port_lo ≤ port_hi`,
`port_hi − port_lo ≤ 8000` and `samples ≥ 2`.

| Own | Peer | Own mode |
|---|---|---|
| cone or unknown | cone, unknown or not stated | ordinary |
| cone | symmetric | spray |
| unknown | symmetric | spray (if the NAT turns out symmetric the attempt fails and the session stays relayed) |
| symmetric | cone | dial |
| symmetric | unknown or not stated | none (the peer would not spray back) |
| symmetric | symmetric | mutual if both ranges are narrow, else none |

The initiator's offer comes first and states `nat`, the range and `samples`, but no `mode`; the
responder computes its mode from that offer and states it in the answer. The initiator computes its
own mode from the answer and runs it only when the answer's `mode` is the counterpart (dial ↔
spray, mutual ↔ mutual, ordinary ↔ ordinary); any other pair means none. The responder runs the
mode it stated on PUNCH_SYNC. `mode` is a statement, not a command: it never makes a side send
anything that its own function would not choose.

**Targets.** Every target IP still obeys step 2: the IP of `PEER_ADDR` or of the peer's card. Only
the ports are new, and only the sender of datagrams chooses them. Ports below 1024 are never targets.

**Roles.** dial and spray: the noise3 initiator is still the session initiator (step 4), whichever
side is symmetric. mutual: neither side has a stable address, and the end with the **lower node ID**
is the noise3 initiator (it sends Init), the other answers; if it lacks the other's noise3 key the
mode is none.

**Datagrams.** Every punching datagram is a junk datagram of step 4 (`uniform(32, 256)` bytes of
random content) until a flow is found; then the usual Init (≤ 24, step 4) follows. Nothing else is
ever sent and no fixed-size or fixed-content packet appears.

- *dial* (symmetric side): opens up to 256 UDP sockets, each sends junk to the cone peer's address
  from `PEER_ADDR` and listens for the peer's datagrams. A socket that receives any datagram from
  the peer's IP is the hit (its spray, its junk that passed the filter, or its Init): the others are
  closed. If this side is the noise3 initiator, it sends Init from
  the hit socket to the peer's listener; otherwise it answers with junk from the hit socket, and the
  peer takes that datagram's source address as the target for its Init.
- *spray* (cone side): from the socket of its noise3 listener sends junk to the symmetric side's IP
  across up to 900 ports: a narrow range swept after widening it by 4000 on each side (clamped to
  1024..65535), otherwise random over 1024..65535, in shuffled order. The source address of the
  first datagram it receives from that IP is the target for step 4.
- *mutual*: each side opens up to 64 sockets; each socket sends junk to exactly one guessed port of
  the other's range (one destination per socket keeps a symmetric mapping stable). The socket pair
  where both guessed right is the hit. A socket that receives a datagram from the port it aimed at
  answers with one junk datagram (its peer may have stopped sending); the lower-ID side then sends
  Init from its hit socket.

A datagram that only looks like one from the peer (a forged source) is still a hit, but the Init from
the hit socket then fails the inner noise3 handshake. If the Init from the hit socket does not
complete within 3 s, the attempt is considered failed.

Once a flow completes its inner QUIC handshake, step 5 applies: PATH_BIND on stream 0, no new Noise
handshake.

**Limits.** Per attempt: punching phase 3 s; then the Init after a hit gets its own 3 s, which runs
from the hit and is not extended by the 5 s of step 6; at most 960 punching datagrams in all from one
node, the answer junk of dial and mutual included (an average of 320 per second with ±3 % jitter on
absolute deadlines, so late wake-ups do not accumulate), of which spray at most 900; at most 256
sockets (64 in mutual); at most 2 birthday attempts running on a node at once. Attempts per session,
retry delay and PUNCH_OFFER interval are those of step 6.

**Where it is off.** Birthday punching sends no datagram, and the mode is not offered (`nat` and
`mode` omitted), when any of these holds: noise3 is not allowed to this peer (not the same country,
D21); the feature `birthday-punch` or `path-migration` was not negotiated; the node is in guard mode
or anonymous mode; traffic goes through a proxy; the profile flag `birthday` is off (it is off on
mobile under battery saver, [platforms.md](platforms.md) §2).

**Reports.** The node counts birthday attempts and successes in the connection report; the report
carries counts only, never an address or port of a peer.

**Security notes.** The sender's cost is bounded by the limits above; a peer cannot raise it by
offering a wide range (the spray budget is fixed) and the target IP can never be chosen by the peer
(step 2), so the spray cannot be pointed at a third party (V4). The ports in an offer are visible to
the peer only (end-to-end session). The packets look like step 4's junk, which they already are on
every noise3 path.

### 6.5 Limits

Relay side: 16 circuits per session, 32 per source IP, 200 in total; idle 5 minutes; 4 GiB per
circuit; 16 GiB per peer per day; 50 Mbit/s per peer; 256 registered rendezvous IDs per node.

Later: relay as a QUIC-level path ("relay is a path"), multi-hop circuits, paid relaying.

## 7. exit/2 (service 6)

The VPN exit. Streams are opened by the client to an exit whose card has the `exit` flag.

| Type | Frame | Body | Max |
|---|---|---|---|
| 0x40 | TCP_CONNECT | `{ string host = 1; uint32 port = 2; uint32 flags = 3; bytes epoch = 4; }` | 288 |
| 0x41 | RESULT | `{ uint32 code = 1; }` codes in [registries.md](registries.md) §10.4 | 8 |
| 0x42 | DATA | raw bytes (payload is the data, not protobuf) | 16384 |
| 0x43 | UDP_OPEN | `{ uint64 req = 1; uint32 flags = 2; bytes epoch = 3; }` | 40 |
| 0x44 | UDP_OK | `{ uint64 req = 1; uint32 session = 2; uint32 code = 3; }` | 32 |
| 0x45 | UDP_PKT | `{ string addr = 1; bytes data = 2; }` (stream fallback for UDP) | 65800 |
| 0x46 | ACCOUNT_GET | `{ }` | 0 |
| 0x47 | ACCOUNT | `Account` (below) | 2048 |
| 0x48 | VOUCHER | `{ uint64 req = 1; bytes owner = 2; bytes pubkey = 3; bytes cumulative = 4; bytes sig = 5; bytes code_hash = 6; }` | 512 |
| 0x49 | VOUCHER_RESULT | `{ uint64 req = 1; bool ok = 2; uint32 error = 3; uint64 credit = 4; bytes cumulative = 5; }` | 64 |

Timeouts: TCP_CONNECT 10 s to RESULT, UDP_OPEN 5 s, ACCOUNT_GET 5 s, VOUCHER 20 s.

- **Access generation.** An exit that hands out links carries a generation in each link
  ([objects.md](objects.md) §10.1, `e`). The client copies it into `epoch` of every TCP_CONNECT and
  UDP_OPEN; the exit answers `denied` (the same policy answer as for an unconfirmed client) when the
  field names another generation. The exit stores its current generation across restarts and moves
  to a fresh 16-byte value when the owner revokes the link (or turns the sharing off), so an old link
  never works again. A
  tunnel with no field is generation 0, which is the state before the first revoke: an old client
  that does not know the field keeps working until the owner revokes, and is then refused.

- **Client identity.** A client MUST connect to an exit under a **per-exit client identity**: a
  separate random account key and device key per exit (stored locally, never derived from the
  mnemonic), with a one-device list and a minimal unlisted peer card. The exit never learns the
  client's messenger identity; access comes from payment, not identity.
- TCP: the client sends TCP_CONNECT and MAY send DATA frames immediately (fast open). The exit
  answers RESULT, then DATA in both directions; stream FIN is TCP FIN. `host` ≤ 253 bytes.
- UDP over datagrams: `EXIT_UDP` payload is
  `session(varint) ‖ pkt(u16) ‖ frag_idx(u8) ‖ frag_count(u8) ‖ [addr_len(u8) ‖ addr] ‖ data`, where the
  address part is present only in fragment 0 (V3). At most 8 fragments; the exit reassembles at most 64
  incomplete packets per session and drops them after 2 s.
- Accounting: the exit pushes ACCOUNT when the credit crosses 50 %, 10 % and 0 of the last purchase, and
  every `uniform(45, 75)` s while tunnels are open; clients do not poll (V2).
  ```
  message Account {
    uint64 price = 1;            // must equal the card's ExitOffer.price; clients refuse to auto-pay otherwise (V5)
    uint64 credit = 2;           // bytes
    uint64 free_left = 3;        // bytes
    string pay_address = 4;      // only to served clients (K6)
    string pay_tag = 5;          // "ef2:" + 16 hex, random per (exit, client identity), stored by the exit
    uint64 min_pay = 6;
    repeated uint32 assets = 7;
    bytes vault = 8;             // vault parameters, as in v1, protobuf-encoded
  }
  ```
- Vouchers use the existing TON vault contract and voucher cell (`EFV1`). `code_hash` names the vault
  code; exits accept only codes on their allow-list. An exit caps unpaid credit per vault at
  `min(deposit, 0.05 TON)` (V5). **Decision D40:** v2 ships with the current vault. Its owner and key
  are the same for every exit the client pays, so colluding exits (and the chain) can link a client's
  payments across exits; this is a stated residual risk ([security.md](security.md) §4.8), and a vault
  contract v2 with per-exit payment keys is on the payments roadmap.
- The exit resolves names with DoH or DoT and a cache, never with the host's plaintext resolver (K6).
  It checks the **resolved** address (after DNS, against rebinding) and refuses private, loopback,
  link-local and reserved destinations.
- Rate limits per client identity: 20 new TCP connections per second, 256 distinct TCP targets per
  minute; 64 UDP sessions, 256 targets per UDP session, 2000 UDP packets per second (V4).
- `unreachable` covers refused, reset and timed out alike (Decision D19). This hides "closed" from
  "filtered"; it does not hide "open" (`ok`), and response times still differ. An exit MAY delay
  `unreachable` to a uniform time within its connect timeout.
- Padding: exit streams use PADDING frames according to the exit address's shape profile, including on
  hidden exits (V2: v1 hidden exits did not pad at all).
- Codes: 0x100 `payment-required`, 0x101 `policy`.

### 7.1 Exit speed rating

**Decision D38.** v1's bandwidth probe (an exit sending bursts on request) is not in v2: it was an
amplification vector (V4). Clients rate exits from traffic they pay for anyway:

- **Passive measurement.** For every tunnel stream that carries at least 1 MiB in one direction over at
  least 2 s, the client records the goodput (bytes over the active transfer time, excluding idle gaps
  longer than 500 ms) per exit and direction. The rating is the median of the last 20 samples, shown
  with their count. Samples taken while the client's own link was saturated by other traffic are
  discarded.
- **Manual test.** Only when the user starts it: the client downloads (and, for upload, posts) through
  the exit a test object from a speed-test URL in its configurable list (default: none; the user or
  the distribution sets it), for at most 25 MiB or 10 s, as ordinary tunnel traffic counted against the
  client's credit, at most once per exit per 10 minutes.
- There is no exit-side frame or endpoint that makes an exit send data that its client did not request
  through its own tunnel: no bursts on request, no amplification. Ratings stay local; they are not
  published (a published rating could be gamed).

Later: vault contract v2 with code version and per-exit payment keys (K6, V5), MASQUE, resumable
tunnels across paths.

## 8. files/2 (service 7)

File transfer between two nodes over their session (direct or relayed). The offer travels inside a
chat/2 message: file ID (16 bytes), size, Merkle root, chunk size 65536, name, MIME type, sender node
ID.

| Type | Frame | Body | Max |
|---|---|---|---|
| 0x40 | WANT | `{ bytes fid = 1; repeated Range ranges = 2; }`, `Range { uint64 start = 1; uint32 count = 2; }`, ≤ 256 chunks per WANT | 4096 |
| 0x41 | CHUNK | `{ bytes fid = 1; uint64 index = 2; repeated bytes proof = 3; bytes data = 4; }` | 67584 |
| 0x42 | CANCEL | `{ bytes fid = 1; uint32 reason = 2; }` 1 cancelled, 2 declined, 3 unavailable | 32 |
| 0x43 | DONE | `{ bytes fid = 1; }` | 32 |

- Integrity: the Merkle tree of v1 (leaf = SHA-256(0x00 ‖ chunk), node = SHA-256(0x01 ‖ l ‖ r), RFC
  6962 shape); each CHUNK carries its audit path to the offered root.
- Confidentiality and replay protection come from the session; there is no per-transfer key. The
  bytes are served only under the WANT rule below. P7: v1 used one key for all group members and a
  frame handler that did not know the sender.
- Flow control as in v1 (AIMD window 16–256 chunks, RTO `max(1.5 s, 3·srtt)`), resume from a bitmap.
- **The offer does not name a group.** A file sent to a group, a channel or a thread is the `att` of a
  `MSG` event of the conversation log (conversation-log.md §2.5); the group, channel and thread come from
  that event, never from the sender's words. The offer carries no group, channel or thread.
- **Accepting an offer from a non-contact.** A node accepts an offer for a file from a sender that is
  not a contact only if its own log holds a `MSG` event whose `att.fid` is that file, whose author is
  the sender, the author is a member of that conversation, and the author may write in that channel
  (`RightsIn`: admins only, slow mode, mute, timeout). Otherwise it refuses silently: the refusal looks
  the same as for a file it does not have (CANCEL with reason 3, unavailable), so a non-member cannot
  tell whether the file exists in the group. A file does not appear in a group the sender is not in.
- **Serving a WANT.** A node serves a WANT for a file only to a requester who is a member of the
  conversation whose `MSG` event carries that `att.fid`, and who may read that event's channel
  (`RightsIn`). Otherwise it answers CANCEL with reason 3. Which conversation a file belongs to comes
  from that event, never from the request or the offer. The author applies this rule, and so does every
  other node that holds the file.
- Later: multi-source fetching, encrypted store-and-forward of files through mailboxes.

## 9. call/2 (service 8)

Voice, video and screen sharing, relayed through a tree of participants. Signalling and media keys
travel only over end-to-end sessions between participants (direct or sealed relay paths), so relays
outside the call see neither (P8).

### 9.1 Signalling

| Type | Frame | Body | Max |
|---|---|---|---|
| 0x40 | SIGNAL | `{ bytes origin = 1; bytes body = 2; bytes sig = 3; }` | 65536 |

- `body` is a `CallSignal` protobuf with the v1 actions as an enum (tree manifest, heartbeats, join,
  leave, stream announcements, subscriptions, NACK, feedback, …) and the v1 fields as typed fields.
- Signals forwarded beyond the first hop (manifests, announcements, joins) are signed by the
  originator's identity: `sig = Ed25519(origin key, "echofog/call2/signal" ‖ body)`, over the exact bytes
  (P8: v1 signed a re-serialised JSON). Hop-local signals (ping, NACK) are authenticated by the session
  and carry no signature.
- A **join** is sent **unicast to the call's coordinator** over the joiner's session; it is not
  flooded room-wide. Only the actions marked as flooded (tree manifest, coordinator heartbeat,
  stream announce and close, tree update, coordinator election, VAD state) travel over the voice
  tree, and those are forwarded and signed. A join is signed as well because the coordinator may
  relay it, but it stays a single unicast request to the coordinator.
- A join signal carries the joiner's **per-call** media signing key (a fresh Ed25519 key per call,
  not per join) and a fresh 16-byte `join_salt`. A rejoin in the same call reuses the call's signing
  key; the new `join_salt` still gives a new encryption key (§9.2).
- A join to a call with a door carries a signed **door ticket** (§9.4.5) in the optional member
  `ticket`, and a member that can coordinate such a call says so in `door_v`; calls without a door
  never read either.
- `msg_id = 0` is invalid: a signal that carries it is dropped, not deduplicated.
- Timestamps and the replay windows of call signals use the **corrected** clock — the offset of
  [handshake.md](handshake.md) §7 — not the raw clock. The handshake and card checks keep using the
  raw clock; only call signalling applies the offset.
- `CALL_SIGNAL` datagrams duplicate lossy signals (NACK, reports) for low latency. Timeout for
  request-like signals: 2 s.

### 9.2 Media packet v3

`CALL_AUDIO` / `CALL_VIDEO` datagram payload:

```
kind(u8) ‖ epoch(u8) ‖ sender(u8) ‖ stream(u8) ‖ gen(u8) ‖ seq(u32) ‖ ts(u32) ‖ frag_idx(u8) ‖ frag_count(u8) ‖ fragment
```

- `kind`: 1 audio, 2 video, 3 heartbeat, 4 screen audio, 6 video FEC. `sender` is the sender's index
  in the current tree manifest (replaces v1's 32-byte ID), `stream` its stream index, `gen` the low 8
  bits of the sender's join counter in this call.
- **Confidentiality** against everyone outside the call: AES-256-GCM under a per-sender, per-join key
  ```
  k_sender = HKDF-SHA256(ikm = epoch_secret, salt = empty,
                         info = "echofog/call2/sender-key" ‖ sender_device_id(32) ‖ join_salt(16), L = 32)
  nonce    = stream(u8) ‖ kind(u8) ‖ 0x0000 ‖ seq(u32) ‖ 0x00000000
  aad      = the unit header (the fields before frag_idx)
  ```
  Because every join has a new `join_salt`, a sender that restarts or rejoins and starts `seq` at 0
  again uses a new key: no nonce is reused (audit: rejoin in the same epoch). A sender MUST NOT send
  media until it has received the current epoch secret after its (re)join.
- A unit is `ciphertext ‖ tag` (the nonce comes from the header and is not sent), split into at most 16
  fragments.
- **The `frag_idx` byte.** Bits 0–3 are the fragment index (0–15, since `frag_count ≤ 16`). Bit 7 flags a
  hop cap and bits 4–6 hold its value. The hop cap is a hop-local label: each hop removes it on arrival,
  before any XOR or check, and sets its own on departure. It is not authenticated; a receiver only reads it.
  A false cap from a relay is no worse than the relay's ability to cut layers. The cap bits are outside
  `header_i` and the AAD, so they never change a tag.
- **Datagram size.** The call media ceiling stays **1232 bytes** per datagram in v2.0, as in the
  runtime's `MaxDatagram`. The 1242-byte media budget is not adopted here: 1232 stands until the TEO
  decides the wire budget, and a sender does not raise it in the meantime.

### 9.3 Batched source authentication

Every member knows `epoch_secret` and could compute anyone's `k_sender`, so the key does not
authenticate the sender (P1). **Decision D39:** senders sign **batches** of units with their per-call
media key (announced in their signed join), one signature per batch.

**Batches.** A batch is a run of consecutive `seq` values of one `(sender, stream, kind)`. It closes
when it holds 5 units (audio and screen audio: 100 ms at 20 ms frames), 8 units (video, FEC,
heartbeat), or when 100 ms have passed since its first unit, whichever comes first.

**CALL_AUTH datagram** (type `0x13`), sent right after the last unit of a batch:

```
kind(u8) ‖ epoch(u8) ‖ sender(u8) ‖ stream(u8) ‖ gen(u8) ‖ first_seq(u32) ‖ prev_count(u8, 0..16) ‖ count(u8, 1..16)
  ‖ h_(first_seq − prev_count) … h_(first_seq + count − 1) (16 bytes each) ‖ sig(64)
h_i = SHA-256("echofog/call2/unit" ‖ header_i ‖ ciphertext_i ‖ tag_i)[0:16]
sig = Ed25519(media_key, "echofog/call2/batch" ‖ all bytes of CALL_AUTH before sig)
```

`prev_count` hashes of the **previous** batch come first, then the `count` hashes of this one.

`header_i` is the unit header: the fields `kind` through `ts`, that is everything before `frag_idx`. These
are the same bytes as the AAD of §9.2.

- **Redundancy.** Each CALL_AUTH also covers the previous batch, so every unit is authenticated by two
  consecutive authenticators: losing one CALL_AUTH loses nothing. Receivers and relays may NACK a
  missing CALL_AUTH by `(sender, stream, kind, first_seq)` like a fragment, for the rare loss of two in
  a row.
- **Loss inside a batch.** Because the authenticator lists every unit's hash, a receiver verifies each
  unit it has on its own: lost units do not prevent verification of the others, and a unit recovered
  later (NACK, FEC) is verified against the same list for 1 s after the CALL_AUTH arrived. If both
  authenticators covering a batch are lost and a NACK does not recover one within 500 ms, the batch's
  units stay unverified.
- **Candidates.** Until verification, a receiver keeps up to 4 candidate units per `(sender, stream,
  kind, seq)` with different hashes; a relay forwards the first candidate at once and holds the others
  until the batch verifies, then forwards the verified one if it was not the first. Only verified units
  are marked in the replay window (P1). An insider who injects units with a victim's numbers can delay
  the victim's units by at most the authentication lag; it can neither suppress nor forge them.
- **Playout and latency.** Units MAY be decoded and played as they arrive, so batching adds **no
  playout latency**. Authentication lags by up to one batch (≤ 100 ms) plus the CALL_AUTH's one-way
  delay; an insider's forged media can therefore be heard or seen for at most about 100–200 ms before it
  is detected. A unit whose hash does not match a verified authenticator, or a CALL_AUTH whose signature
  fails, makes the receiver stop playing that sender's unverified units for 2 s and report the sender
  to the coordinator. A client MAY offer a strict mode that plays only verified units, at the cost of
  up to 100 ms (audio) of added latency.
- **Cost.** An audio CALL_AUTH with 5 + 5 hashes is 1 (type) + 11 + 160 + 64 = 236 bytes per 100 ms,
  about 19 kbit/s per audio sender, against about 26 kbit/s for a 64-byte signature on each of 50
  units per second; for video, whose units are large, the overhead is negligible. CPU drops five-fold:
  10 signatures per second per audio stream instead of 50, and as many verifications per receiver.
  Latency cost: none for playout; authentication lag up to 100 ms plus one-way delay.
- `epoch_secret` of epoch 0 is `HKDF-SHA256(ikm = room secret, info = "echofog/call2/epoch" ‖ u32(0))`.
  On every join, leave or kick the coordinator draws a new random epoch secret, sends it to each
  participant over its end-to-end session, and switches `uniform(1.5, 2.5)` s later; a kicked member
  never receives it.
- **Epoch-scoped indices.** `sender` and the other manifest indices are meaningful only within one epoch.
  Within an epoch participants keep their indices. A new manifest with different indices is introduced only
  together with a change of epoch, which already happens on every join, leave or kick. A unit and a
  CALL_AUTH are read against the manifest of the epoch named in their own header. A receiver keeps the
  previous epoch's manifest map for 5 s after its switch. A batch never crosses an epoch change: at the
  switch the sender closes its current batch and sends its CALL_AUTH before the first unit of the new epoch.
  `gen` distinguishes a re-entry of the same sender within the same epoch; with the per-join `join_salt`
  it keeps keys and nonces apart (§9.2).
- **Interim v1 media (0.3.0).** Until T9.3c connects media v3 to the runtime, the product sends media
  format v1 inside SEALED sessions and has no handler for `CALL_AUTH`. A node in that state
  **discards** an incoming `CALL_AUTH` (0x13) datagram; it must not pass it to the application as
  media or treat it as a signal. [security.md](security.md) §4.26 describes the interim v1 per-unit
  signature and the remaining forgery window.
- NACK retransmissions have a budget per child (at most 2× the child's recent receive rate); claimed
  relay capacity is capped by measured upload (P1).
- Later: MLS epochs (`mls`), SFrame-style headers, a constant-rate shaping profile for calls (P9), a
  WebRTC-shaped carrier for cross-border calls.

### 9.4 Voice rooms and their door (knock)

A voice room, or the call of a group, may open **only to the people its starter or a moderator lets in**
(MSG-KNOCK-1b). The door is not a screen: it is enforced by the **coordinator of the call**. Whoever the
coordinator did not let in gets no place in the tree and no media key, and what is said stays unreadable
to them. This section replaces the door of MSG-KNOCK-1, which was never released; its fields `n`, `w`,
`t` and the kind `rcfg` do not exist (and `t` now belongs to a throw, MSG-FUN-7).

The door adds **no frame and no byte** to the media wire. It adds optional members to three things that
exist: the call announcement (an application message over chat/2, metadata prefix `fogcall2:`), the
call's join signal (§9.1: `ticket` and `door_v`) and the coordinator's signed tree manifest. Vectors: `vectors/door.json`.
Threats and the test that closes each: [door-threats.md](door-threats.md).

#### 9.4.1 Rules

1. **Inside means seated.** A person is inside a call with a door only if the coordinator *seated* them:
   it took a verified ticket (§9.4.5) and issued them the current media key (§9.3). The seat table of the
   coordinator is the only record of who is inside. A keep-alive (`alive`), a `call` announcement, a
   heartbeat, a tree manifest from somebody else, a card, a chat message — none of these puts anyone
   inside, and none gives a right at the door.
2. **Who opens.** In 0.3.x only two kinds of person open the door: the **starter** of the call and a
   **moderator of the group** (the right `Manage` of the group, as the coordinator's own copy of the
   group log shows it). A person already inside does not open the door for others. The mode "any member
   opens" is a separate later specification and has no field here.
3. **Opening is a signed ticket.** The permission to enter is one signed record (§9.4.5): the call, the
   person's call-layer peer, a lifetime of at most 30 s, the opener. The coordinator verifies it; an
   answer after its end is a refusal.
4. **The door lives as long as the call.** It is a property of the call, set by the starter when the call
   is made and never changed. Leaving, a kick and the end of the call remove the seat; coming back is a
   new knock. Nothing about a door is stored after the call.
5. **Refusals are indistinguishable.** Every refusal is silence (§9.4.8).
6. **The receiver judges.** Rates, sizes and who may do what are checked by the node that receives, and
   what a modified sender sends beyond them is dropped (§9.4.7).

#### 9.4.2 Terms

| Term | Meaning |
|---|---|
| starter | the member whose `call` announcement made the call; the first coordinator |
| opener | the starter or a moderator who signs a ticket |
| knocker | the member who asks to enter |
| peer | the call layer's peer of a member: its **device ID** (§9.1, the `d` of the announcement) |
| coordinator | the call layer's coordinator of the media of the call (§9.1, §9.3); it may change (§9.4.6) |
| seat | the coordinator's record that a peer is inside, with the media key issued to it |

#### 9.4.3 The call id of a call with a door

A call with a door has a **bound call id**: `c = hex(SHA-256("echofog/call2/door-id" ‖ starter_node(32) ‖
lp8(group) ‖ lp8(room) ‖ salt(16)))`, where `lp8` is one length byte (at most 64) and the bytes, `room`
is empty for the group's own call, and `salt` is 16 random bytes the starter draws and announces (`sl`).
The id therefore commits to the starter: **only the starter's announcement can carry it**. A node that
receives an announcement for a door call recomputes the id from the sender's node ID, `g`, `r` and `sl`
and drops the announcement when it differs. Consequences that the rest of this section relies on:

- who started a call is not a claim in a field (`f`, `o`) but a fact the id proves;
- an announcement cannot take over, shadow or duplicate the call of somebody else: there is no second
  record of the same id, and an id of another room's call never matches this room;
- the invite secret of the room is no longer the call id; a call with a door does not use the invite's
  key for media at all (§9.4.9), and the invite's proof carries no authority for entry.

A call without a door keeps its id as before.

#### 9.4.4 Messages

All are application messages over chat/2 inside the group, JSON, `v = 1`, kinds as below; unknown
members are ignored and unknown kinds dropped. `g`, `r`, `c` are as in the call announcement.

| Kind | From → to | Members (besides `v`, `k`, `g`, `r`, `c`) |
|---|---|---|
| `call` | starter → group | `d` coordinator peer, `f` starter node ID (must equal the sender), `dv = 1` marks a door, `sl` salt (hex, 16 bytes). Without `dv` it is a call as before |
| `alive` | any in the call → group | as before; `dv` repeats the door; **liveness only**, never a seat |
| `leave`, `end` | as before | as before |
| `knock` | knocker → group | `kp` the knocker's peer (hex device ID) |
| `knockcancel` | knocker → group | none: the knocker takes its knock back |
| `admit` | opener → knocker only | `tk` the ticket (base64url without padding, at most 540 characters) |

**Registry entries.** These announcement members and kinds are entered in the registry of call events
([call-events.md](call-events.md) §1, §3) under the names below; `t`, `p`, `x`, `s`, `e` belong to other
entries and the door never uses them, and the members `n`, `w` and the kind `rcfg` of MSG-KNOCK-1 are not
entered. The door's kinds are **lifecycle kinds** in the sense of call-events.md §2 (like `call`,
`alive`, `end`, `leave`), not ephemeral events: they take part in the life of the call and have a
meaning for the coordinator. Note one difference from call-events.md §2: there, "the members in the
call" are the accounts that announced the call, which is what a screen shows; for a call with a door
that set is **presence for display only** and is never the set of people who are inside (§9.4.1).

| Member | Type | Used by | Limit |
|---|---|---|---|
| `dv` | number | `call`, `alive` | the door's version, 1; absent: no door |
| `sl` | string | `call` | 32 hex characters (the 16-byte salt of §9.4.3) |
| `kp` | string | `knock` | 64 hex characters (the knocker's device ID) |
| `tk` | string | `admit` | base64url without padding, at most 540 characters (a 393-byte ticket is 524) |

An `admit` is the largest door message: its whole `metadata` stays under the 1024 bytes of
call-events.md §1 with the longest group, room and call id the door allows (§9.4.3); a message above the
limit is dropped before it is parsed, and the knocker's wait ends by the timer (§9.4.8).

- **There is no `deny` and no `rcfg`.** A refusal is silence (§9.4.8). The room's setting "knock first" is
  only the default the **starter's client** reads when it makes a call; it is a convenience of the
  starter's client, never an input of any check, and it changes no call that is going on.
- `knock` is addressed to the room's members; only the starter and the moderators act on it, the others
  drop it.
- `admit` is sent to the knocker alone (a direct chat/2 message); the group does not see the ticket.

#### 9.4.5 The ticket

```
ticket = "EFDT" ‖ ver(1) ‖ lp8(call_id) ‖ lp8(group) ‖ lp8(room)
       ‖ peer(32) ‖ knocker_node(32) ‖ opener_akey(33)
       ‖ issued_at(u64) ‖ not_after(u64) ‖ nonce(16) ‖ sig(64)
sig    = Ed25519(opener key, "echofog/call2/door-ticket" ‖ every byte of the ticket before sig)
```

`ver` is 1. Integers are big-endian, times are unix seconds of the **corrected clock** (§9.1).
`opener_akey` is the opener's account key (objects.md §1, with its type byte); the opener's node ID is its
SHA-256. A ticket is at most 400 bytes and has no trailing byte. `issued_at` is the opener's clock when it
signs; `not_after − issued_at` is at most **30 s** and positive. `nonce` is 16 random bytes, new for every
ticket.

The knocker puts the ticket into its **join signal** as the new optional member `ticket` (in the v1 JSON
of the join payload: `"ticket"`, hex; in the call/2 `CallSignal`: an optional bytes member `door_ticket`,
the number to be taken from the registry together with the other join members). A join without a ticket
to a call with a door is refused (unless it is a return within the grace of §9.4.6).

**The coordinator verifies, in this order, and a failure of any step is a refusal:**

1. length ≤ 400, magic, `ver = 1`, every length byte ≤ 64, no trailing byte;
2. `not_after − issued_at` is in 1..30;
3. `call_id`, `group` and `room` are those of this call;
4. `peer` is the **authenticated origin** of the join signal (§9.1: the session's peer, or the signer of a
   relayed join) and `knocker_node` is the node ID of that peer's account;
5. `issued_at ≤ now + 5`, and `now ≤ not_after` (no grace after the end; five seconds of skew are
   accepted only on the side of `issued_at`);
6. the `nonce` was not taken before in this call;
7. the opener's node ID (SHA-256 of `opener_akey`) is the **starter** (the node ID the call id commits to)
   or a node that holds `Manage` in the group according to the coordinator's own copy of the group log; a
   coordinator that does not know the group refuses;
8. the signature verifies under `opener_akey`.

The signature is checked last so that cheap checks bound the work an attacker can cause. On success the
coordinator records the nonce (until `not_after + 5 s`; at most 256 are kept, and a full table refuses
new tickets rather than forgetting old ones), seats the peer and issues the key (§9.4.6). A ticket seats
one peer once: a second join with the same nonce is a refusal even from the same peer.

Two openers may answer the same knock. The knocker then holds two valid tickets; the first join seats it
and the second is the idempotent join of a peer that is already seated (§9.4.6). A refusal of the
opener's wish after a ticket was signed cannot recall it: the ticket's 30 s is the longest the door
stays open for it.

#### 9.4.6 The coordinator

- **Seats and keys.** In a call with a door the members of the call layer are exactly the seats. A peer
  that is not seated is not a member for any purpose: it receives no key, no manifest, no relayed unit,
  and its heartbeats do not add it. The media key is random from the first seat and changes on every
  join, leave and kick (§9.3); the invite's key is never used.
- **Idempotent join.** A join from a peer that is already seated and carries the same per-call media
  signing key changes nothing and needs no ticket.
- **Leave, kick, end.** An explicit `leave`, a kick and the end of the call remove the seat at once; a
  new join needs a new ticket. A removed peer's old tickets are useless: their nonces stay taken until
  they expire.
- **Silence is not leaving.** A peer that stops answering for the call layer's dead-peer timeout is
  dropped from the tree (as today) but its seat is kept for a **return grace of 60 s**: a join from the
  same authenticated peer inside the grace is admitted without a ticket (this is what a reconnect needs,
  RECONNECT-1). After the grace, or after an explicit leave or kick, the seat is gone.
- **Limits.** One join with a ticket per peer per 2 s; a peer that sends 8 refused joins in 60 s is
  ignored for the next 60 s; at most as many seats as the call layer's participant limit.
- **Coordinator change.** Only a **seated** member that announces door support (`door_v ≥ 1` in its
  join profile) may be elected coordinator of a call with a door; when none is left the call ends (fail
  closed). The tree manifest the coordinator signs carries the door: `door = 1`, the starter's node ID, the
  `salt` and the seats (peer and per-call media key of each). A new coordinator adopts the seats of the
  last manifest signed by the previous coordinator and verified by every member; a peer that is not in
  it needs a ticket. **For 30 s after taking over, the new coordinator takes no ticket** (it has lost the
  table of used nonces); a knocker in that window knocks again.
- **Door is immutable.** `door` in the manifest and `dv` in the announcement never change during a call.
  A coordinator that reads `dv` or `door` of a value it does not know treats the door as **on**.

#### 9.4.7 Knocks: the receiver judges

A node that receives `knock` acts on it only if all hold, and drops it silently otherwise:

- the call is a call with a door that this node knows with a verified id (§9.4.3);
- the sender is a member of the group with the right to speak in the room, as this node's copy of the
  group log shows;
- this node is the starter or holds `Manage` (it is somebody who may open);
- the sender has no knock waiting here, and its last accepted knock for this room was at least **20 s**
  ago;
- fewer than **16** knocks wait in this call, and this node has accepted fewer than **8** knock messages
  in the last second across all its rooms.

A waiting knock is kept for **30 s**, then dropped without a trace; `knockcancel` from its sender, an
answer, the end of the call and a restart drop it too. The queue is memory only. A `knockcancel` from a
sender whose knock is not waiting is silence and creates no state. The screen of the opener shows at
most 16 names; the screen of the knocker shows only "waiting" and then either "let in" or "nobody
opened". A knocker accepts an `admit` only when it has a knock of its own waiting for that call, the
sender is the starter or a moderator by its own copy of the group log, the ticket names its own peer and
node, and `not_after` is still ahead; it sends the join at once and not after the ticket's end.

#### 9.4.8 Refusals are indistinguishable (AD20)

Nothing in the door answers "no". A knock that is not acted on, an `admit` that is never sent, a join
that fails any step of §9.4.5, a join to a call that does not exist, to a call without a door, to a room
the sender is not in, to an ended call — every one of them produces **no frame and no change of state
visible to the sender**; the sender's call layer times out as it does for a room that is not there. The
knocker's screen has two outcomes: let in, or "nobody opened" after 30 s; an opener who declines does
nothing at all. Counters and logs of refusals keep no call id, no peer and no node ID.

#### 9.4.9 Media keys

A call with a door never seals its media with the invite's key (that key is in every link and
announcement the knocker may have seen); it draws a random key from its first seat and rotates it as
§9.3 says. The proof of the invite carries no authority for entry; the ticket does.

#### 9.4.10 Versions and old clients

- **Announcement.** `dv` absent: a call as before. `dv = 1`: a door of this section. A `dv` greater than
  the reader knows is read as an unknown door, which is a door: the reader offers no join without a
  ticket path and never takes the door for off.
- **Old client in a call with a door.** It ignores `dv`, `sl`, `kp`, `tk`; it shows an ordinary call and
  its join (with the invite's proof and no ticket) is refused by the coordinator in silence: it cannot
  join, and it cannot see that a door was the reason. It never becomes coordinator (it announces no
  `door_v`). Nothing else of its calls changes.
- **Old coordinator.** A coordinator that does not know doors admits invite holders, so no door exists
  under it. A call with a door is therefore started only by a client that knows doors (the starter's own
  client is the first coordinator), and the election rule of §9.4.6 keeps every later coordinator door
  capable.
- **Ticket.** `ver` is 1; another value is refused. A later version adds a version, never changes a
  field of this one.
- **Messages.** New members are optional; new kinds are dropped by old readers.

#### 9.4.11 What is kept

In memory of the coordinator: seats, used nonces (until expiry), the grace records. In memory of a node
that may open: the queue of knocks. In the call record of every member: the door flag, the salt and the
starter. On disk: nothing. A restart ends the call for the node (the room dies with the node), and with
it every door.

#### 9.4.12 Not in 0.3.x

The mode in which any member may open the door; opening by a vote; a door that changes during a call; a
ticket that carries a name or a message; and recalling a ticket. None of them has a field here.
