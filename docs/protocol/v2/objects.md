# L5 signed objects, node card, links

Everything a node states about itself is a **signed object**: one envelope format, one signature rule,
stored and forwarded byte-for-byte. Test vectors: [vectors/signed-object.json](vectors/signed-object.json),
[vectors/node-card.json](vectors/node-card.json), [vectors/link.json](vectors/link.json).

## 1. Algorithm-tagged keys (L7)

```
akey = alg(u8) ‖ key bytes             (length fixed by alg, registries.md §8)
```

- Ed25519: `akey = 0x01 ‖ pub(32)`, 33 bytes. X25519: `0x02 ‖ pub(32)`. ML-KEM-768: `0x03 ‖ ek(1184)`.
- Text form: `<alg name>:<base64url-nopad(key bytes)>`, e.g. `ed25519:…`. Text forms are for humans and
  logs; the wire always uses `akey`.
- **Two identity keys (Decision D35).** Every person has an **account key** (Ed25519, derived from the
  mnemonic at `m/44'/999'/account'/0'`; the root of the path is in [README.md](README.md) §5.1) and every installation has a **device key**
  (Ed25519, random, generated on the device and never derived from the mnemonic). The account key signs
  the list of its devices (§6); the device key signs everything else the device publishes (cards,
  prekeys).
- `node_id = SHA-256(akey)` of the **account** key (Decision D1). It is the identity contacts, links
  and chats use, and it never changes when devices are added, replaced or removed.
- `device_id = SHA-256(akey)` of a device key. It names one installation in the network: DHT position,
  routing-table entry, session admission, the responder ID bound in the handshake.
- In v2 an account has exactly one device; formats and rules already work for several.

## 2. Signed object envelope

### 2.1 Layout

| Field | Size | Content |
|---|---|---|
| `fmt` | 1 | `0x02` — envelope format of v2 |
| `label_len` | 1 | 1..64 |
| `label` | `label_len` | ASCII label from [registries.md](registries.md) §7.1 |
| `alg` | 1 | signer algorithm tag (a signature algorithm) |
| `signer` | by `alg` | signer public key (Ed25519: 32) |
| `seq` | 8 | `u64`, ≥ 1, strictly increasing per (signer, label) |
| `not_after` | 8 | `u64` unix seconds; the object is invalid after it |
| `body_len` | varint | length of `body` |
| `body` | `body_len` | canonical protobuf (§2.3) |
| `sig` | by `alg` | Ed25519: 64 |

```
sig = Sign(signer_sk, envelope[0 : offset_of_sig])
```

The signature covers every byte before it: format, label, algorithm, signer key, `seq`, `not_after`
and the exact body bytes. For the hybrid tag `ed25519+mldsa65` (reserved), `sig` is the Ed25519
signature followed by the ML-DSA-65 signature over the same input, and both MUST verify.

**Decision D7 (signature input).** The design draft wrote `Sign(label ‖ body)`. v2 signs the whole
prefix instead: the label is length-prefixed (no ambiguity between label and body), and the algorithm,
key, `seq` and expiry are covered, so none can be swapped without breaking the signature.

**Decision D8 (seq and expiry in the envelope).** `seq` and `not_after` are envelope fields, not body
fields, so the DHT and caches can order, replace and expire objects of labels they do not understand
(K3: v1's DHT rejected unknown record kinds).

### 2.2 Verification

A receiver MUST check, in this order, and reject the object on the first failure:

1. `fmt = 0x02`; `label_len` in 1..64.
2. `alg` is a known signature algorithm. Unknown: the object is *unusable* (skipped), not malformed.
   (This comes before the length checks because the key and signature lengths depend on `alg`.)
3. Lengths consistent; total length within the label's envelope limit ([registries.md](registries.md)
   §7.1, §9); for **any** unknown label (whatever its prefix), the generic limit of 2048 bytes.
4. Signature: Ed25519 per RFC 8032 §5.1.7 with the canonical-`S` check (`S < L`). The signer key MUST
   be a canonical point encoding (y < p) and MUST NOT be of small order. Implementations MUST NOT verify
   over a re-encoding.
5. `not_after > now − 60` (60 s skew) and, for a known label, `not_after − now ≤ max lifetime + 60`,
   where the maximum is the label's largest (for `echofog/card/2` 30 days; the scope limit is applied
   in step 7).
   For an **unknown** label the object is not rejected for a long lifetime: a store treats it as
   expiring at `min(not_after, receipt + 24 h)` (it is clipped, so objects of labels introduced later
   are still stored and forwarded by older nodes).
6. `body` is canonical (§2.3) and parses as the label's message.
7. Label-specific rules (sections below).

**Schemas.** The message definitions in this specification are normative. Implementations keep a
machine-readable copy; the reference one is `echofog-core-oss/internal/v2/objects/pb/objects.proto`,
which also declares `ServiceOffer` ([handshake.md](handshake.md) §7) and `ShapeProfile`
([wire.md](wire.md) §9). Where the two differ, this text wins.

Objects are stored and forwarded as the exact received bytes. `object_id = SHA-256(envelope)`
identifies a specific object; two objects with the same `(signer, label, seq)` and different bytes are
**equivocation**. Every receiver, DHT nodes included, keeps the one with the smaller `object_id`
(one deterministic rule, so all honest nodes converge on the same object), and treats the signer as
misbehaving.

### 2.3 Canonical protobuf

A body is canonical when:

1. fields appear in strictly ascending field-number order; the elements of one repeated field are
   consecutive;
2. a non-repeated field appears at most once;
3. scalar fields with the default value and empty strings and bytes are omitted. An embedded message
   field is present exactly when the message is present, even if it is empty (`ExitOffer exit` with all
   fields zero is a free exit, not an absent one); elements of repeated fields are never omitted;
4. repeated numeric scalar fields are packed;
5. all varints (tags, lengths, values) use the shortest encoding;
6. groups (wire types 3 and 4) do not occur;
7. nested messages of known types are canonical by the same rules.

Unknown fields are allowed, kept byte-for-byte and covered by the signature. For unknown fields a
receiver checks only rules 1 (ascending field numbers; equal numbers only consecutively, since the
field may be repeated), 5 and 6. A receiver MUST reject a body that breaks a rule it can check (P4: one
object, one encoding).

**Extension rules for all object bodies.** Readers MUST ignore unknown bits of flag fields and treat an
unknown enum value (for example a `role` value) as the documented default ("unknown": for `role`, an
ordinary user). Count limits on repeated fields are **validity** limits: a reader counts every element
up to the decoder's hard ceiling (the envelope byte limit) and rejects a body with more elements than
the documented limit. It MUST NOT silently keep the first N and ignore the rest. The only exception is
`next_keys` in §9, which a section explicitly calls a processing limit: there the reader keeps the
first N and skips the rest.

## 3. Node card (`echofog/card/2`)

### 3.1 Body

```
message NodeCard {
  uint32 proto_ver = 1;                 // 200
  bytes  hs_key = 2;                    // akey (x25519): the Noise static key
  repeated uint32 l1_suites = 3;        // L1 suites accepted, preference order
  repeated Addr addrs = 4;              // ≤ 16
  repeated MaskKey mask_keys = 5;       // ≤ 8
  uint32 role = 6;                      // registries.md §11
  uint32 flags = 7;                     // registries.md §11
  repeated ServiceOffer services = 8;   // ≤ 16; same message as in HsInit
  repeated uint32 features = 9;         // ≤ 64
  ExitOffer exit = 10;                  // §4; live only with flag `exit`
  repeated string shop = 11;            // ≤ 3, each ≤ 200 bytes (§3.5)
  string release = 12;                  // build version, ≤ 32 bytes, e.g. "0.3.0"
  bytes  account = 13;                  // akey of the account key; REQUIRED
  bytes  prekeys_hash = 14;             // SHA-256 of the current prekeys/2 envelope; optional
  HsKey  prev_hs = 15;                  // previous handshake key during a rotation (handshake.md §7.1)
  uint32 scope = 16;                    // 0 public, 1 peer, 2 invite (§3.2)
  bytes  invite_id = 17;                // scope invite: the invitation's pass_id (8 bytes)
  bytes  devices = 18;                  // the account's current devices/2 envelope; REQUIRED
  ClusterRef cluster = 19;              // operator cluster membership; cluster.md §2
  MaskKey lan_mask = 20;                // peer scope only: the masking key of the LAN listener (auto-lan.md §5.3)
}

message HsKey {
  bytes  key = 1;                       // akey (x25519)
  uint64 not_after = 2;
}

message Addr {
  uint32 suite = 1;                     // L0 suite, registries.md §6.1
  string host = 2;                      // IP literal or DNS name (≤ 253); empty when url is used
  uint32 port = 3;
  string url = 4;                       // ws2: wss:// URL (≤ 512)
  uint32 mask = 5;                      // 1-based index into mask_keys; REQUIRED for every v2 suite
  bytes  params = 6;                    // SuiteParams, canonical protobuf
  uint32 flags = 7;                     // bit 0: bootstrap (accepts XX handshakes); others 0
}

message MaskKey {
  bytes  key = 1;                       // akey (x25519, 33 bytes): tagged like every other key (L7)
  uint64 not_after = 2;                 // upper bound of acceptance; ≤ card not_after + 7 days
}

message SuiteParams {
  string sni = 1;                       // reality2-*, ws2: cover / inner SNI (≤ 253)
  ShapeProfile shape = 2;               // wire.md §9
}
```

### 3.2 Rules

- The envelope signer is the **device** key; `device_id = SHA-256(signer akey)`. The card is valid only
  if `devices` is a valid `echofog/devices/2` object signed by the key in `account` and lists the
  signer. Then `node_id = SHA-256(account)`. A receiver keeps the newest valid device list per account
  (highest `seq`) and treats a device missing from it as no longer belonging to the account.
- `proto_ver` MUST be ≥ 200; a card with a lower value is invalid.
- Lifetime (`not_after − now`) at most **7 days** for scopes `public` and `peer`, at most **30 days**
  for scope `invite` (Decision D12); the limit depends on the `scope` field, not on a flag. A node
  republishes when less than 2 days remain or anything changes.
- `seq` SHOULD be `max(previous seq + 1, issue time in unix seconds)`; one counter per node covers all
  scopes.
- **Scopes.** A node issues cards of three scopes:
  - `public` (0): the card stored in the DHT and passed in PEX. It MAY contain `reality2-*` and `ws2`
    addresses (wire.md §3, §4.4), and MUST NOT contain `noise3` addresses or the masking keys they use
    (wire.md §2.1).
  - `peer` (1): sent only inside sessions (`HsResp.card`, `HsFinish.card`, `CARD_UPDATE`) to peers the
    node chooses; may contain everything. Receivers MUST NOT forward or publish it.
  - `invite` (2): delivered in an invitation link (§10.3); carries `invite_id`; never forwarded. One
    exception: an address-less `invite` card may be carried in a reach record (event kind 14) of a
    group's end-to-end encrypted log, whose secret is a group one; it never leaves the group
    ([drafts/reach-card.md](drafts/reach-card.md) §6, W4). A second exception: the owner may publish an address-less invitation
    link under its user name ([names.md](names.md) §3).
- **Scope and flag consistency** (validity rules):
  - a `public` card has neither `unlisted` nor `invite-scoped` and no `invite_id`;
  - an `invite` card has an 8-byte `invite_id` and both `unlisted` and `invite-scoped`;
  - `invite_id` and `invite-scoped` appear only in `invite` cards;
  - an unknown `scope` value is valid, gets none of the public-scope permissions, and is never
    published or forwarded.
- **Exit offer and flag.** `exit` present without flag `exit`: valid, the offer is not live (ignored).
  Flag `exit` without `exit`: invalid.
- A receiver keeps, per (device ID, scope, `invite_id`), only the valid card with the highest `seq`, and
  never merges fields of different cards. To dial, it uses the most recent of its cards for that node.
  SNI, role, addresses and masking keys come **only** from cards (K4).
- A `public` card with `role = server` MUST list at least one camouflaged address (`reality2-*` or
  `ws2`), unless it has flag `domestic-only` (then it is never dialed across a border;
  [wire.md](wire.md) §1). `peer` and `invite` cards are exempt: they reach peers and invitees who may
  use noise3 (wire.md §2.1).
- `flags.unlisted`: receivers MUST NOT pass the card to third parties (PEX, DHT `NODES` replies) and
  MUST NOT publish it. Hidden and anonymous nodes set it; they issue no public card.
- `hs_key` and `prev_hs` become bound to a device ID **only when a handshake completes with that key**
  (the key proves possession of the matching private key); a card alone creates no binding. A card
  whose `hs_key` or `prev_hs` is already bound to a different signer is rejected
  ([handshake.md](handshake.md) §7).
- Every address with a v2 suite has a valid `mask` index; every masking key is referenced by at least
  one address (counting all addresses). A card with more than 8 masking keys is invalid: the count
  limit of §2.3 is a validity limit, so the reader rejects it and does not keep the first 8.
- Size: the encoded envelope is at most 15360 bytes (it carries a device list of up to 10752).

### 3.3 How a card travels

Verbatim, as the same bytes, in all of: invitation and contact links (§10), bootstrap lists, PEX
`CARDS`, DHT `NODES` and `VALUE` replies, `HsResp.card`, `HsFinish.card`, `CARD_UPDATE`. A card
received in any of these is verified before use; an unverifiable card is dropped silently.

### 3.4 Multi-device

v2 ships one device per account, with the full two-level structure in place (Decision D35):

- each device has its own device key, card, handshake key, masking keys and prekeys object (bundles
  per device, not per person);
- the account key signs the device list (`echofog/devices/2`, §6), which every card embeds;
- a verifier accepts a device as the account's only if the account's current device list contains the
  device key;
- restoring the mnemonic on a new installation creates a **new device** (new random device key) that
  the account signs into the list; the old device can be removed from it. The node ID stays the same;
- chat/2 encrypts to the device named by the prekeys it uses; fan-out to several devices of an account
  is specified when multi-device ships, without any change of node IDs.

### 3.5 Shop links

`shop` lets an exit operator point to a page where people can buy access or contact them.

**Decision D17 (shop links).** Only `https://` URLs (including `https://t.me/…`) and
`echofog://contact?…` links are valid; anything else invalidates the card. Also invalid: user
information (`user@`), an empty host, whitespace, control characters or backslashes anywhere in the
link. Unicode host names are allowed (clients show them in punycode). A client:

- shows a shop link only with an "external resource, run by the node's operator" label, and shows the
  registrable domain in punycode (no look-alike Unicode);
- hides links whose domain resembles the project's own domains;
- warns that payments made outside the TON vault are not protected by EchoFog;
- shows it only for nodes whose valid cards it has seen for at least 14 days and whose local rating —
  which counts vault-paid traffic that was actually delivered, not only age — is at or above the
  client's threshold;
- never opens, fetches or previews the link automatically.

### 3.6 CARD_UPDATE

With feature `card-push`, either side may send a newer card of itself on the control stream. The
receiver applies the normal rules (higher `seq` wins).

A receiver limits the frames of one session: it takes at most 3 at once and then one per 10 s, and drops the rest
without checking or storing them. A dropped card arrives again with the next handshake.

## 4. Exit offer

**Decision D6 (exit offer inside the card).** The exit offer is a sub-message of the card, not a
separate signed object: one description of a node (V6), one `seq`, one signature. A price change is a
new card.

```
message ExitOffer {
  uint64 price = 1;                     // micro-USDT per MiB of tunnel traffic
  uint32 free_kib = 2;                  // free test traffic per client per day
  uint32 upload_kbps = 3;               // operator's claimed capacity
  string region = 4;                    // ISO 3166-1 alpha-2, upper case
  uint32 policy = 5;                    // bit0 TCP, bit1 UDP, bit2 port 25 blocked, bit3 DNS via DoH/DoT
  uint64 relay_price = 6;               // micro-USDT per MiB for relay/2; 0 = free
  repeated uint32 assets = 7;           // 1 USDT on TON, 2 TON
}
```

Not in the offer, unlike v1 (K6): neighbour lists, payment addresses (sent inside exit/2 to served
clients only), SNI outside the signed address list.

## 5. Prekeys (`echofog/prekeys/2`)

The chat/2 PQXDH bundle ([services.md](services.md) §4), signed by the identity key through the
envelope, so the v1 bundle signatures (`ECHOFOG_PREKEY_BINDING_V1/V2`) are retired.

```
message Prekeys {
  bytes  ik = 1;                        // akey (x25519): X3DH identity DH key
  bytes  spk = 2;                       // signed prekey, raw X25519, 32 bytes (fixed by the label)
  uint64 spk_created = 3;
  bytes  kem = 4;                       // raw ML-KEM-768 encapsulation key, 1184 bytes; REQUIRED
  uint64 kem_created = 5;
  repeated bytes opks = 6;              // one-time prekeys, 32 bytes each, ≤ 32; absent in DHT copies
  bytes  seal_kem = 7;                  // raw ML-KEM-768 key sealed envelopes go to, 1184 bytes; REQUIRED
}
```

- `ik` is the device's X3DH identity DH key, X25519, random per device (v1 derived it at index 1' of
  the account; v2 keeps that path unused so that every device has its own).
- The envelope signer is the device key, which the account's device list vouches for.
- KEM key ID = `SHA-256(kem)`, as in v1. SPK rotates every 7 days and old ones are kept 35 days; the
  KEM prekey likewise.
- Lifetime ≤ 30 days. Every v2 bundle carries `kem`; a bundle without it is invalid, which removes the
  v1 downgrade window (audit item P1).
- `seal_kem` is the device's own key for sealed envelopes (services.md §4.2): a new one every 30 days,
  the one before it accepted for 60 days more. A bundle without it is invalid.

## 6. Device list (`echofog/devices/2`)

```
message DeviceList {
  repeated Device devices = 1;          // ≤ 16
  uint32 last_lane = 2;                 // the highest lane number ever given out; never goes down
  repeated bytes revoked = 3;           // akeys of removed devices, ≤ 64
  uint64 reset_seq = 4;                 // seq of the last takeover; 0: none
  bytes by = 5;                         // akey of the device that signed this list
  bytes by_sig = 6;                     // its signature
  repeated ChainEntry chain = 7;        // changes of the primary device, oldest first, ≤ 32
}
message ChainEntry {
  uint32 kind = 1;                      // 1: handover, 2: takeover
  uint64 seq = 2;                       // seq of the list that made the change
  bytes from = 3;                       // handover: the primary device before
  bytes to = 4;                         // the primary device after
  bytes sig = 5;                        // handover: by `from`; takeover: by `to`
}
message Device {
  bytes  key = 1;                       // akey of the device identity
  uint64 added = 2;
  uint32 flags = 3;                     // bit 0: primary
  string label = 4;                     // ≤ 32 bytes
  uint32 lane = 5;                      // 1..63: the device's lane in the conversation logs; 0: none
  uint64 added_seq = 6;                 // seq of the first list that held the device; carried unchanged
}
```

Signed by the account key; lifetime ≤ 30 days; the primary device republishes it when less than 10 days remain. An empty
list is a valid object, but no card can be valid with it; entries with unknown key tags are skipped.
Required
from v2.0: every card embeds a list, and the account's list is also stored in the DHT under the account's node ID.
The envelope is at most 10752 bytes.

**Two signatures.** Every device of an account holds the account key, so a list also names the device that made it:
`by` and `by_sig`, the device key's signature over `"echofog/devices/2/by" 0x00 ‖ account ID ‖ seq (u64) ‖
not_after (u64) ‖ body without by_sig`. The account key then signs the whole, `by_sig` included. A signed list flags
exactly one device primary. A chain entry is signed over `"echofog/devices/2/chain" 0x00 ‖ account ID ‖ kind (u8) ‖
seq (u64) ‖ len(from) (u8) ‖ from ‖ len(to) (u8) ‖ to`; entries are in rising `seq`, none above the list's, and
`reset_seq` is the `seq` of the last takeover. A signer keeps the last 32 entries and, whatever its age, the last
takeover.

A list **without** `by` has no chain: it is that of an account whose single device never changes (a server), or what a
device that the account's list does not hold puts into its own cards. It settles nothing: any signed list replaces it,
and it never replaces a signed one. Such a list holds only while its term does. The term of a **signed** list inside a
card, an introduction or a member letter is not judged, and a reader goes on using the list it accepted after its term:
only the primary device can renew it.

**Lane numbers** (services.md §10.1). When a list names more than one device, the primary device
numbers those that have none: itself first (1 for the device the account began on), then the others,
each above `last_lane`, and it puts a number on a device it links in the list it hands over. A number
is not given out again. Past 63 a linking is refused. Two lists signed apart may give one number to
two devices; the list with the highest `seq` holds, and the device it does not give the number to
takes the one the primary gives it next.

`seq` is `max(previous seq + 1, issue time in unix seconds)`, the previous one being the highest of any list of the
account the signer has seen, taken or not (none on a new or restored profile).

**Which list a reader takes.** A reader keeps, without end, the list it accepted (with its chain) and the union of
`revoked` of all lists it accepted. Lists are ordered by `reset_seq` first and `seq` second: a list after a later
takeover is newer whatever the numbers say, so a device that never saw the highest `seq` can still take the account
over, and the lists from before a takeover never come back. A list no device signed counts as `reset_seq` 0. L replaces C
only if all of this holds:

1. both signatures and the chain hold, L.reset_seq > C.reset_seq, or they are equal and L.seq > C.seq;
2. a device in both keeps its `added_seq` and `lane` (the device a takeover made primary
   takes a new lane);
3. no device of L and not L.by is among the removals the reader remembers, and L.by is not in L.revoked.
   L.revoked need not contain C.revoked;
4. the primary device of L follows from the one the reader knows: start at C's primary device, or at `to` of the last
   takeover with `seq` > C.reset_seq; walk the handovers that come after it with `seq` > C.seq; the walk must end at
   L's primary device, and L.by is that device, or the `from` of a handover made by L itself. A handover that does not
   start where the walk stands refuses the list, unless the chain is full (32 entries): then only rule 5's check of who
   signed applies.
5. Meeting an account for the first time (no C), L.by is L's primary device and not in L.revoked.

**Who signs.** Only the primary device: it renews, links, removes and hands the role over (and the new primary device
signs the list again at once). A device that is not primary never signs the account's list, expired or not; neither does
a profile restored from the recovery phrase.

**Takeover** is for a person whose primary device is lost: any profile that is not a copy made by a link signs a list
that holds itself alone, as primary, in the next free lane, with a takeover entry and every device it knows of in
`revoked` (the last 64 if there are more: readers keep what they saw).

A device publishes to the DHT only the accepted list that holds it.

**Removal is explicit.** A device is removed when a list its account's devices accept names its key in `revoked`; or
when that list lacks it and `reset_seq` is above its `added_seq`. A list that merely lacks a device says nothing about
it: such a device reads nothing new and waits. A removed key is never listed again.

**Threat model.** Variant A: the account key is on every device. These rules stop honest software, stale lists and
removed devices (a removed key signs nothing that is taken). Whoever **extracted** the account key can make a new device
key and sign a takeover with it; readers that see it take it. A reader meeting an account for the first time cannot tell
which of two holders of the key is the owner. A takeover reaches only those the new device gets in touch with (its
card and its introduction carry the list): one restored from the phrase knows no contacts, so until then the old
devices stay in use for the others. This is an accepted limit.

**What a removed device is refused.** A receiver that counts a device of an account as removed (above: a list it
accepted named the key in `revoked`, or a takeover left the device out) takes nothing from the device: no session
(it refuses after message 3, ends a live one with `GOAWAY` `device-revoked` and dials none), no letter and no
ratchet message. A list that merely lacks a device refuses nobody. Queues of the account that the removed device knows are
not closed by this: whoever holds them still reads what is put there.

## 6a. Anchors (`echofog/anchors/1`)

The mailbox relays (anchors) an account receives mail on.

```
message Anchors {
  repeated Anchor anchors = 1;          // 1..2
}
message Anchor {
  bytes node = 1;                       // node ID (32), not zero
  bytes hs_key = 2;                     // akey (x25519): the Noise static key
  repeated Addr addrs = 3;              // 1..4, as in the card (§3.1)
  bytes mask_key = 4;                   // akey (x25519); every address has mask = 1 and means this key
  uint32 operator = 5;                  // 1 ours, 2 volunteer
}
```

Signed by the account key; `seq` and `not_after` are those of the envelope; lifetime ≤ 30 days.
Envelope ≤ **640** bytes (body ≤ 508). It is not stored in the DHT: it travels in the intro of a first
message ([services.md](services.md) §4.3).

A reader refuses the whole object when: the signature or the term fails; there are 0 or more than 2
anchors, or the same node twice; a node ID, a key or the operator class is missing or unknown; an anchor
has 0 or more than 4 addresses; an address has no suite, not exactly one of host and url, a host above
253 bytes, a host without a port, or a mask other than 1; or `seq` is below the highest one the reader
knows for that account (equal is the same object). The reader also checks that the signer is the account
it asked about.

## 7. Mailbox hint (`echofog/mailbox-hint/2`)

A person's public first-contact queues ([services.md](services.md) §5). Contacts get private queues
inside end-to-end messages instead.

```
message MailboxHint {
  repeated Hint hints = 1;              // ≤ 4
}
message Hint {
  bytes  relay = 1;                     // device ID of the mailbox relay
  bytes  queue = 2;                     // 16-byte public queue ID
  uint64 not_after = 3;
  bytes  relay_card = 4;                // optional: the relay's card (unlisted relays); at most one per object
}
```

Lifetime ≤ 6 hours. The body is at most 6144 bytes, so it fits up to 4 hints and at most one relay
card (a relay card in a hint is bounded by the size of the body).

## 8. Name binding (`echofog/name/2`)

A person's claim to a blockchain name (`alice.ton`). The format is defined here; resolution against the
chain is specified with the `names` service later. Limits: body ≤ 512 bytes, envelope ≤ 768 bytes.
**v2 nodes do not store or serve this kind in the
DHT** ([dht.md](dht.md) §2): without an on-chain check, any signer could squat a name.

```
message NameBinding {
  string name = 1;                      // normalised name
  uint32 system = 2;                    // 1 TON DNS, 2 Telegram usernames (t.me)
  bytes  owner = 3;                     // the name owner's account when signed (≤ 64 bytes)
  uint64 issued = 4;
}
```

## 9. Release manifest (`echofog/release/2`)

The object body carries the manifest and co-signatures:

```
message ReleaseObject {                 // body of echofog/release/2
  bytes manifest = 1;                   // canonical Release message
  repeated CoSig cosigs = 2;
}
message CoSig {
  bytes key = 1;                        // akey of a release key
  bytes sig = 2;                        // Sign(key, "echofog/release-cosign/2" ‖ SHA-256(manifest))
}

message Release {
  string version = 1;                   // "0.3.0"
  uint64 released_at = 2;
  repeated Policy policies = 3;
  repeated Artifact artifacts = 4;
  repeated bytes next_keys = 5;         // akeys to add to the release key set, ≤ 3
  string notes_url = 6;                 // https only
  repeated bytes revoked_keys = 7;      // akeys removed from the release key set
  string min_version = 8;               // "X.Y.Z": the oldest version that may be installed or kept; empty = no bound
  bytes bootstrap_list = 9;             // signed official entry list (T5.6); additive
  bytes route_rules = 10;               // signed country rules file (SURV-8); additive, <= 8192 bytes
}
message Policy {
  string component = 1;                 // "proto", "l1:1", "svc:3", "obj:echofog/card/2", "l0:2"
  uint32 min_supported = 2;
  uint32 recommended = 3;
  uint64 deprecated_after = 4;
}
message Artifact {
  string platform = 1;                  // "windows-amd64", "linux-arm64", "android-arm64", …
  string name = 2;
  bytes  sha256 = 3;
  uint64 size = 4;
  string url = 5;                       // https only
}
```

**`min_version` (T12.4e).** A strict `X.Y.Z` (no leading zeros, no leading `v`, all three parts
present). It must not be above `version` of the same manifest (a manifest that does so is invalid). The server installer and `update` refuse a version below it and below the installed one; a deliberate rollback needs an explicit flag and never goes below `min_version`. The field is additive: a node that does not know field 8 keeps it as an unknown field, and the signatures cover it.

**`bootstrap_list` (T5.6).** The signed official entry list of the release, carried with the manifest so the update flow delivers it (the list is not a protocol frame of its own). It is the output of `efv2-release bootstrap-sign`: a body of T5.5 list lines with its own `seq`, term and Ed25519 signature by a release key, accepted only when the signature verifies, the term has not passed and its `seq` is newer than the applied list (the format and the check live in `internal/v2/bootstrap`). The field is additive: a node that does not know field 9 keeps it as an unknown field, and the manifest signatures cover it. A manifest with the field stays within the `echofog/release/2` record limit (registries.md §9).


**`route_rules` (SURV-8).** The signed country rules file (`efv2-rules sign`) of the release, field 10, at most 8192 bytes, additive like `bootstrap_list`: older nodes keep it as an unknown field, the manifest signatures cover it. A node uses it only if the file also verifies under its separate rules key; see `route-rules.md`.

**Decision D16 (release keys, revised).** Builds carry 3 release public keys (the initial key set). The
project maintainer holds the three private keys, each on separate offline media.

- **Threshold.** A manifest is valid only with signatures by **2 distinct keys** of the current key set:
  the envelope signer plus at least one `CoSig` over the same manifest. Release keys are never node
  keys.
- **Key set.** The current set is the compiled set, plus `next_keys`, minus `revoked_keys`, of every
  applied manifest in order. A manifest that changes the set must be valid under the set before the
  change, and its 2 signers must not be among the keys it revokes. The set never has more than 5 keys
  and never fewer than 2.
- **seq.** The envelope `seq` MUST equal `released_at`; a reader rejects a manifest with
  `released_at > now + 86400` or `released_at` ≤ that of the last applied manifest. A manifest cannot
  block later ones with a huge `seq`.
- **Discovery.** Manifests are stored in the DHT under the key
  `SHA-256("echofog/dht2/release" ‖ u32(day))`, independent of the signing key ([dht.md](dht.md) §2),
  so rotated keys are found by old builds; servers also return the latest manifest in pex/2.
- **Counts.** `next_keys` ≤ 3 is a processing limit (the first 3 are used). Revoked keys and
  co-signatures with unknown algorithm tags or bad signatures are skipped, not errors.
- **`deprecated_after`.** After `deprecated_after`, versions of the component below `recommended`
  count as below `min_supported` (still subject to the never-lock-out rules).
- **One major version.** A manifest may raise `min_supported` of a component by at most one major
  version relative to the last applied manifest's effective value (for `proto`, 200 when none was
  applied). One major version is 100 for `proto` (200 → 300) and 1 for every other component. A larger
  raise is clipped to that step, not rejected.
- **Never lock out.** Rules in [versioning.md](versioning.md) §5.
- **Notify only.** Artifacts are information for the user and for package managers. A client shows
  that an update is available (and "required" below `min_supported`) with the version, the notes URL
  and the artifact hashes; it never downloads or installs an artifact by itself.

## 10. Links v2

### 10.1 Format

```
echofog://join?v=2&card=<card64>[&s=<secret64>][&e=<gen64>][&i=<intro64>][&n=<entry64>]

card64   = base64url-nopad( method(u8) ‖ data )
           method 0x00: data = the signed card envelope
           method 0x01: data = raw DEFLATE (RFC 1951) of the signed card envelope
secret64 = base64url-nopad( S ), S = 16-byte access secret
gen64    = base64url-nopad( G ), G = 16-byte exit access generation
intro64  = base64url-nopad( LinkIntro ), at most 16384 bytes after decoding
```

```
message LinkIntro {
  bytes devices = 1;      // devices/2 envelope, at most 10752
  bytes prekeys = 2;      // prekeys/2 envelope, at most 8192
  bytes anchors = 3;      // anchors/1 envelope, at most 640 (§6a)
  QueueRef queue = 4;     // services.md §4.2.1, role link, not_after set
}
```

- `n` is an optional unsigned entry line, the last parameter: `bootstrap-list.md` §5. A bad `n` is
  dropped and does not break the link.
- Parameters appear in the order `v`, `card`, `s`, `e`, `i`; unknown parameters are ignored; a link
  with `v` other than 2 is refused with "made by another version".
- `i` introduces the owner of the link: the keys to write a first message with and the queue of this
  link on the anchors, so that the message needs no session with the owner. The link has no signature
  of its own: every object of `i` is signed, and a reader refuses the whole link unless the device
  list and the anchors are signed by the account of the card, the prekeys are those of the device of
  the card and named by the list, the queue has the role link and lies on one of the anchors, and no
  object or queue has ended. A missing object, another role or a length above its limit refuses the
  link too. A link without `i` reads as before. The whole link stays at most 48 KiB.
- `e` is the exit access generation of the link (`services.md` §7). It is a **bearer value**, not a
  field of the card: a card is public, so a new generation written there would be readable by the
  holder of an old link. The exit refuses a tunnel that names another generation. A link without
  `e`, and a client that sends none, are generation 0; after the owner revokes the link (or turns the
  sharing off) the exit's generation is a fresh 16-byte value and every older link stays refused,
  including after a restart.
  It is additive: an old client that does not send the field works only while generation 0 is
  current.
- **Link and card must match.** A link with `s` MUST carry a card of scope `invite` whose `invite_id`
  equals `pass_id(S)` ([handshake.md](handshake.md) §5); a link without `s` MUST carry a card of scope
  `public`. Any other combination is refused.
- An encoder SHOULD use the shorter of the two methods (0x00 on a tie). Decoders MUST accept both and
  MUST stop inflating after 15361 output bytes (a card is at most 15360).
- The link is complete: the first carrier can be masked and the card verified offline. No DHT lookup
  is needed to connect.
- Web form, for messengers that do not open custom schemes:
  `https://<join page>/join/#` followed by the link without `echofog://`. The join page may sit
  under a path (`https://admiralcore.github.io/echofog/join/#join?…` is the published page); the
  part before `/join/` must not carry userinfo, a query or a fragment. The fragment is never sent
  to the web server.

### 10.2 Contact link (public node)

The node's current public card, without `s`.

### 10.3 Invitation link (hidden node)

For each invitation the hidden node mints:

1. a new masking key pair, used only by this invitation (or by a small group of unredeemed invitations
   when a listener's key limit is reached, [wire.md](wire.md) §2.1);
2. a new 16-byte access secret `S` and its pass (`pass_id`, expiry, use count) in local state;
3. an **invitation card**: the node's identity, `scope = invite`, `invite_id = pass_id`, flags
   `unlisted | invite-scoped`, the addresses through which it is reachable, each pointing to the new
   masking key; lifetime ≤ 30 days (Decision D12).

Lifecycle:

- **Redemption.** In the first complete session, the hidden node gives the contact a personal pass
  ([handshake.md](handshake.md) §5) and a peer-scope card whose addresses use the node's **contacts
  masking key**. The invitation pass is then used up (if its use count allows only one entry).
- **Contacts key.** One key (per listener) shared by all contacts, rotated at least every 30 days: the
  node sends the new peer card to every contact in a session before it stops accepting the old key, and
  keeps the old one until every contact seen in the last 30 days has the new card. Sharing is safe:
  the noise3 selector is keyed on the ECDH secret, so a contact who knows the key cannot recognise
  other contacts' flows passively; at most it can probe actively, which a contact can do anyway.
- **Revoking an unredeemed invitation** deletes its pass and, when no other unredeemed invitation uses
  it, its masking key at once (regardless of `not_after`). If the key is shared with other unredeemed
  invitations, the node reissues those invitations (their holders have no session yet, so they need a
  new link).
- **Revoking a contact** deletes its personal pass; its handshakes then fail with the uniform silent
  close. Its knowledge of the contacts key lets it confirm the node actively, so after revoking a
  contact the node SHOULD rotate the contacts key early.

Because unredeemed invitations have their own masking keys, a leaked link stops working at L0 as soon
as it is revoked.

### 10.4 Short link

A contact link with `i` is longer than one message of some messengers and does not fit a QR code, so
the link handed out is a pointer to it:

```
echofog://join?v=2&k=<akey64>&p=<pointer64>&h=<sum64>[&s=<secret64>][&n=<entry64>]

akey64    = base64url-nopad( the 32-byte Ed25519 account key of the owner )
pointer64 = base64url-nopad( anchor node ID (32) ‖ token (16) )
sum64     = base64url-nopad( SHA-256(full)[:8] )
```

`full` is the link of §10.1 without `s` and `n`, as text. `s` and `n` keep their meaning and stay in
the short link: the anchor is not told the access secret. A link is short when it has `k`; it then
carries no `card`. A reader of the long form only refuses it.

**Where `full` lies.** In a *kept* queue ([services.md](services.md) §5.2) on a mail anchor of the
owner that is in the signed anchor list (handshake.md), whose card readers of that list hold; with no
such anchor the long link is handed out. The owner does not wait for the anchor: while the card is not there
it hands out the long link and says so. A client that takes a link into its list of entry nodes fetches `full`
of a short one first. One item per version of the link:

```
queue = HKDF-SHA256(ikm = token, salt = empty, info = "echofog/link2/card-queue", L = 16)
seed  = HKDF-SHA256(ikm = token, salt = empty, info = "echofog/link2/card-auth",  L = 32)
auth_key = the Ed25519 public key of seed
```

The queue lives 14 days. The owner takes a new token when the queue is 7 days old, so a link handed
out opens for at least 7 days, and puts a new version of `full` into the same queue. Revoking the link
acknowledges every item; an anchor that does not answer then is emptied later, and what the link led
to (the link queue, the pass) is closed at once without it.

**Reading.** `n` is used first (bootstrap-list.md §5), with its consent rules: it may be the reader's only
way into the network. The anchor `p` names MUST be one of the signed anchor list; the reader finds its public
card by its node ID (held, or from the DHT). It reaches the anchor through a relay that is not the anchor,
never directly, with no address asked or punched, under an identity made for this one fetch (the queue is
opened by the key of the token, so the anchor needs to know nobody). It fetches the queue and takes the item
whose sum is `h`. It MUST
refuse the link unless the sum fits and `full` parses and carries a card of the account `k`;
everything of §10.1 is then checked as for a link received whole. No item: the link is revoked or has
ended. An anchor that cannot be reached: the long link is the way, and a client offers it beside the
short one.
