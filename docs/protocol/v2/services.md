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
- DELIVER: 20/s per session. BUNDLE_GET: 2 per minute per session; on direct sessions, and on a
  relayed session that was admitted by a pass or opened with one. On such a relayed session it is
  also limited to 2 per minute and 20 per day per pass, and the limit per network unit does not
  apply (every circuit comes from the relay); other relayed sessions are refused
  ([drafts/reach-card.md](drafts/reach-card.md) §2.1).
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

**Limits.** An actor who holds only part of the target's history cuts the rest: `seen` says what they
saw. A member let in again more than 16 times has more chains than `seen` holds, and a later removal
keeps the newest 16. A role definition that takes rights from a role carries no `seen`. Events signed
by a build without `prev` are in no chain: after a cut of their author they do not count.

**Not covered by these rules.** A build that does not keep to them still takes such events, so copies of
old and new builds can differ until the old ones are updated. A kind a build does not know is refused
without its body: a later kind that is to travel stripped needs a build that knows it.
