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

**Reserved: post-quantum step.** `RatchetHeader` has `bytes pq = 4` (at most 4096 bytes) and
`uint32 pq_version = 5`. A sender leaves both empty: no version is defined. When either is set, the
header in the AD is followed by `pq_version` (4 bytes, big-endian), the length of `pq` (4 bytes) and
`pq` as received. A receiver that does not know the version opens the message as if the field were
absent, and notes it in its journal; it does not refuse the message. A later version that mixes a
KEM secret into the keys may be sent only to a peer known to support it. An ML-KEM-768 step adds at
most 2.3 KB (`ek` 1184, `ct` 1088) to an `Inner`, which moves a short letter from the 480 class to
4320; it is not attached to a letter that would then pass 16608 bytes.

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
  bytes box = 3;          // ChaCha20-Poly1305(k, nonce 0^12, aad = to ‖ eph ‖ kem, Inner)
  bytes kem = 4;          // ML-KEM-768 ciphertext (1088); REQUIRED
}
(kem, ss) = ML-KEM-768.Encaps(SEAL_KEM_recipient)
k = HKDF-SHA256(ikm = X25519(eph_sk, IK_recipient) ‖ ss, salt = empty,
                info = "echofog/chat2/seal" ‖ eph(32) ‖ IK_recipient(32) ‖ SHA-256(kem), L = 32)

message Inner {
  bytes  sender = 1;      // akey of the sender's account key (its node ID is SHA-256 of it)
  bytes  device = 6;      // akey of the sending device key; the sender's device list must list it
  bytes  id = 2;          // 16-byte message ID
  uint64 time = 3;
  oneof body {
    bytes pqxdh_init = 4; // X3DHInit (v1 message, with KEM fields), first message of a session
    bytes ratchet = 5;    // SecureMessage (v1 message)
  }
  Intro intro = 7;        // §4.2.1
  bytes pad = 15;         // §4.2.3
}
```

`IK_recipient` is `ik` and `SEAL_KEM_recipient` is `seal_kem` from the `prekeys/2` of the device the
letter goes to. Both secrets are needed: an envelope stays closed unless X25519 and ML-KEM-768 are
both broken. A receiver refuses an envelope without `kem`; there is no classical form. A device takes
a new `seal_kem` every 30 days and keeps the one before it for 60 days more, so that a letter sealed
to prekeys that were still valid and lay in a mailbox still opens; after that the old private key is
deleted. Relays and mailboxes see only `to`, the ephemeral key, the ciphertext and the size (K7).
A letter to a member of a space (§4.2.2) has the same four fields and other keys: the receiver tries
the member keys first and hands what they do not open to this section. The receiver checks that `sender` matches the identity bound by the
PQXDH init or by the ratchet session; a mismatch drops the message.

#### 4.2.1 Intro

The first message of a new conversation introduces its sender: its card parts and where to answer. The
anchor never sees it.

```
message Intro {
  bytes devices = 1;      // devices/2 envelope
  bytes prekeys = 2;      // prekeys/2 envelope
  bytes anchors = 3;      // anchors/1 envelope, ≤ 640 (objects.md §6a)
  QueueRef private = 4;   // role private
  QueueRef recovery = 5;  // role recovery
  bytes meet_secret = 6;  // 16 bytes: the meeting secret of the account
}
enum QueueRole { QUEUE_ROLE_NONE = 0; LINK = 1; PRIVATE = 2; RECOVERY = 3; SPACE = 4; }
message QueueRef {
  bytes anchor = 1;       // node ID of the mailbox relay (32)
  bytes queue = 2;        // 16-byte queue ID
  QueueRole role = 3;
  uint64 not_after = 4;   // unix seconds the queue ends, not zero
}
```

The parser refuses the whole `Inner` when: `intro` is longer than **16384** bytes as sent; an object is
missing, or `anchors` is above 640; a queue is missing, has another role than its field says, an anchor
or a queue ID of a wrong length, or no end; the meeting secret is not 16 bytes.

Sizes that carry a device list or prekeys, in one place:

| object | at most, bytes |
|---|---|
| `devices/2` envelope (a letter to a member carries it whole at most this long) | 10752 |
| `prekeys/2` envelope | 8192 |
| `anchors/1` of an introduction | 640 |
| introduction (`intro`) as sent | 16384 |

The limits of the parts do not add up to the limit of the introduction: both the largest list and the largest
prekeys do not fit together. The prekeys a device publishes are about 2.6 KiB, and with them the largest list fits.

A frame that carries the device list and prekeys together is at most 16384 bytes, and the receiver refuses a longer one.
The sender keeps within it by itself: an introduction carries the published prekeys, which have no one-time prekeys; a
one-time prekey is asked for apart (BUNDLE, §4.1), as when prekeys are missing. The list and the signed prekey are never
shortened.

**A message with an intro lies in a plaintext bucket of at most 16384** (§4.3): with `intro` set, the
body must parse and its ciphertext be at most 16384 + 40 bytes, else the `Inner` is refused. A sender
whose first message is longer sends the intro in an envelope of its own before it.

Parsing checks the shape only. The signatures of the objects and their binding to `sender` are checked
by the receiver before it keeps anything from an intro.

A queue that is used on two anchors has the same queue ID on both; its `QueueRef` names the first, and
the second is the other anchor of `anchors/1`.

#### 4.2.2 Letters to a member of a space

A member of a space who is not a contact is written to without a ratchet, to the keys of its log
records (`ReachBody.seal_key` and `MemberKeysBody.kem`, drafts/reach-card.md §7.5). The envelope
carries a fourth field:

```
  bytes kem = 4;          // SealedEnvelope: ML-KEM-768 ciphertext, 1088 bytes; else absent
k = HKDF-SHA256(ikm = X25519(eph_sk, seal_key) ‖ ss_kem, salt = empty,
                info = "echofog/chat2/member-seal" ‖ eph(32) ‖ seal_key(32) ‖ SHA-256(kem), L = 32)
box = ChaCha20-Poly1305(k, nonce 0^12, aad = to ‖ eph ‖ kem, content)
```

A parser refuses a `kem` of any other length. The content of such a box is a `MemberLetter`; the
anchor that holds the envelope learns nothing of the sender from it.

```
message MemberLetter {
  bytes devices = 1;      // devices/2 envelope of the sender's account (objects.md §6); usually absent
  bytes device = 2;       // akey of the sending device key, named by that list
  bytes content = 3;      // what the letter carries; its meaning is defined by the delivery of space mail
  bytes sig = 4;          // Ed25519 by the device key
  bytes account = 5;      // akey of the sender's account
  bytes devices_hash = 6; // SHA-256 of the devices/2 envelope the letter is of
  uint64 devices_seq = 7; // its seq
  bytes pad = 15;         // §4.2.3; not under the signature
}
sig over "echofog/chat2/member-letter" ‖ account akey(33) ‖ device akey(33) ‖ to(32) ‖ eph(32)
         ‖ SHA-256(kem)(32) ‖ content          // account: field 5, the signer of the list
```

| Field | Limit | A letter that breaks it |
|---|---|---|
| `account` | an Ed25519 akey, the signer of the list | is refused whole |
| `devices_hash` | 32 bytes, SHA-256 of the list | is refused whole |
| `devices` | absent, or a valid devices/2 object (unexpired unless a device signed it, objects.md §6), ≤ 10752 bytes, with that hash | is refused whole |
| `device` | an Ed25519 akey that the list names | is refused whole |
| `content` | 1..49152 bytes | is refused whole |
| `sig` | verifies over the bytes above | is refused whole |

**The list by its hash.** A sender puts its list into every letter to a member until that member has said
that it holds the list of that `devices_seq`; afterwards a letter names the list by hash only and stays in a
small class. A receiver keeps the lists it was sent for 30 days and confirms one that came in a letter with a
letter of its own, `control.devices { has: <seq> }`, at most once in 10 minutes per seq. A confirmation counts
for 7 days. A receiver that is named a list it does not hold checks the signature and the membership first (a letter that
fails them is refused), then leaves the letter unacknowledged with its anchor
and asks: `control.devices { want: <hash> }`. The sender then forgets the confirmation of that member and
answers with `control.devices {}`. The request and the answer carry their sender's list whole. Such a letter is never
acknowledged. The receiver holds some of them to take them as soon as the list comes: at most 2 by one signing
device key, 8 under one account and 32 in all; one past these is only left with its anchor (`need-devices-list`
in the journal). Being held proves nothing about the sender: anybody who can deposit may name a member's account
and sign with a key of their own. Forged letters push real ones out of the held places (which only delays them),
and lie on the anchor for their lifetime, counting in the queue's limits; what a full queue then refuses, the
comparisons bring back for the space log, but not for announcements of voice rooms. A list that was held already
does not start the count of requests anew. Once the receiver has a list of the account, a letter that names by
hash a list it does not hold, says a `devices_seq` not above that of the newest list held, and is signed by a key
that list does not name, is acknowledged and dropped (`forged-device` in the journal); one that says a higher
`devices_seq` may be of a device added since, and stays. With no list ever, such letters lie for their lifetime,
bounded by the queue's limits. A reader that has more than 64 KiB of what it does not acknowledge reads that
anchor again no sooner than after 30 s. A sender is
asked at most 3 times in 24 hours, whatever hashes its letters name: at once, again when a letter of the sender lies down on the anchor after
the last request (not sooner than 10 minutes), and after 8 hours in any case. A member answers one member at
most once in 20 s. The letter is held for 2 minutes and then left with the anchor (`need-devices-list` in the
journal); it is taken when the list has come and the anchor offers it again, and it dies with the item's
lifetime on the anchor (§5.3), counting in the queue's limits until then. It hides no other letter: a reader
goes past what it does not acknowledge. Nobody is asked for the list of an account that is not a member of a
space.

A receiver checks the list, the device, the signature and then the membership, and reads nothing of
`content` before all four pass. The letter is taken only if the account of the list is a member of the
space by the receiver's own copy of the space log and, when the receiver holds a newer device list of
that account, only if that list names the device too. The account, the recipient and the box are under
the signature, so a letter cannot be moved to another recipient or box, nor claimed by another account
that lists the same device. This signature is what authenticates the sender of whatever a letter
carries, a room announcement included.

`content` is a `PersonalMessageProto` that, besides `id` and `pad`, has exactly one of: `conv_event`;
`conv_sync`; `control` with `address_request` or `devices`; or the announcement of a voice room: `metadata` that is
`fogcall2:` and a JSON object of at most 1024 bytes whose `k` is `call`, `alive` or `enter` and whose
`r` is not empty ([call-events.md](call-events.md) §2), the keys written exactly so, with at most a
`timestamp` beside it. Anything else is refused whole. An announcement is taken only from a member of a
space by the receiver's own log, with the checks of call-events.md; the member is the account that signed
the letter.

#### 4.2.3 Lengths of letters

What an anchor or a relay can see of a letter is its length, so a letter has one of a few lengths. The
sender fills `pad = 15` with zeros; a receiver ignores what is in it.

- **`Inner`** (a letter inside a ratchet or an init) is serialised to the next of **480, 1248, 4320,
  16608 or 57568** bytes. An `Inner` above the last class is sent as it is.
- **`MemberLetter`** is serialised to the next of the same classes from **1248** up: a letter to a member
  never has the smallest class.
- The `content` of a letter to a member is padded as a plaintext (§4.3), except that its last step is
  49152, the limit of `content`; a content that does not fit even that is not padded.

### 4.3 Plaintext

The ratchet plaintext is v1's `PersonalMessageProto` with two new fields:

- `Control control = 11` — knock, reset, read receipt and delivery receipt become typed fields instead
  of text prefixes (`fogknock1:`, `fogreset1:`, `fogack1:` are retired; K3);
- `Profile profile = 12`, `CallSignal call = 13`, `bytes card_hash = 14` (below);
- `bytes pad = 15` — the serialised plaintext is padded to the next of 256, 1024, 4096, 16384 or 57344
  bytes (K7). A message that would exceed 57344 bytes is sent as a file (files/2). With ratchet,
  init and envelope overheads, every envelope fits in 61440 bytes and so in one mailbox item.

```
message Profile { uint64 version = 1; string name = 2; bytes avatar = 3; bool hides_presence = 4; }
enum CallKind { CALL_KIND_NONE = 0; INVITE = 1; RINGING = 2; ACCEPT = 3; DECLINE = 4; CANCEL = 5; }
message CallSignal { string call_id = 1; CallKind kind = 2; bytes coordinator = 3; bytes answered_by = 4; }
message MailboxQueues { repeated QueueRef queues = 1; }   // Control.mailboxes = 6
message AddressRequest { bytes nonce = 1; }               // Control.address_request = 7
message DevicesAsk { bytes want = 1; uint64 has = 2; }    // Control.devices = 8, only in a letter to a member
```

| Field | Limit |
|---|---|
| `card_hash` | absent or 8 bytes: the first bytes of SHA-256("echofog/card-hash" ‖ devices/2 envelope ‖ anchors/1 envelope) of the sender's card, the envelopes as they travel in its intro; prekeys are left out, they change every week and no address with them |
| `profile.version` | not zero; the highest one a receiver saw counts |
| `profile.name` | absent (none was given), or 1..64 characters, no space at the ends, no control characters, line separators or direction overrides |
| `profile.avatar` | absent or ≤ 16384 bytes, and a JPEG or a WebP by its first bytes |
| `profile.hides_presence` | the sender asks its contacts not to show it as online or last seen; the highest version counts, as for the rest of the profile |
| `call.call_id` | 1..128 bytes of ASCII letters, digits, `.`, `-`, `_` |
| `call.kind` | 1..5 |
| `call.coordinator` | the device ID of the media coordinator, 32 bytes; absent only in kinds other than invite |
| `control.mailboxes` | 1..8 `QueueRef` (§4.2.1), each with a role 1..4 |
| `control.address_request.nonce` | exactly 8 bytes, random |
| `control.devices.want` | absent or 32 bytes (§4.2.2) |
| `control.devices.has` | a devices/2 seq; absent when `want` is set |

At most one of `control`, `profile` and `call` is set. A plaintext that breaks a rule is refused whole.
`Control.mailbox = 5` (one queue) is still read.

`control.address_request` asks a contact for a fresh address. It is sent to the contact's recovery
queue when the contact's private queue answers "no such queue". The contact answers with an ordinary
message that carries `Inner.intro` (§4.2.1); there is no separate reply type.

**Ringing.** A called device rings for one call of an account at a time (a newer invitation of the same
account turns the older ringing one into a missed call) and for 60 s at most: after that the call is missed
and cannot be answered, whether or not a `CANCEL` arrived.

**Several devices.** A call signal goes to every device of the account's device list, each with its own copy, under one
`call_id`. The caller goes on with the device whose `ACCEPT` or `DECLINE` arrives first (the device that sent the
envelope), and sends the account a `CANCEL` whose `answered_by` is that device's ID (32 bytes; allowed in a `CANCEL`
only). The device named ignores it; any other stops ringing, or leaves the call if it answered too late, and does not
count the call as missed. The devices also tell each other directly (sync.md, `call` and `ring`).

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
- DELIVER: 20/s per session; what is over the rate is closed unanswered, and a sender keeps under it, what it
  has more of waiting for the next second. BUNDLE_GET: 2 per minute per session; on direct sessions, and on a
  relayed session that was admitted by a pass or opened with one. On such a relayed session it is
  also limited to 2 per minute and 20 per day per pass, and the limit per network unit does not
  apply (every circuit comes from the relay); other relayed sessions are refused
  ([drafts/reach-card.md](drafts/reach-card.md) §2.1).
- Delivery when the recipient is offline: mailbox/2 (§5).
- **Delivery receipts wait.** A receipt that left the moment a letter came would tie the two accounts
  together for whoever carries both. The receiver holds the IDs for a random 1–3 s and sends them to an
  account in one `delivered` control (at once when 256 are held). A receipt lost with the process is made
  again when the sender repeats its letter.
- A recipient reached through a mailbox does not say that an envelope did not open, and a ratchet keeps skipped keys
  of four chains only. A sender therefore MAY seal a message that waits in a mailbox anew, under the same `id`, when
  the same device has confirmed a message sent after it and 10 minutes have passed without a receipt for this one; or,
  failing that, when the envelope is a day old and something from that device has opened since it was made. Limits: 8
  times per message (shared with a refusal on a session), 32 per recipient account per hour. A session start,
  controls, receipts and call signals are never sealed anew, nor is what goes to the sender's own account. A new
  envelope does not renew the term of the message: it counts from the first deposit, and past it (7 days) nothing is
  sealed anew, so that the recipient still remembers what it took. Nothing is added on the wire: the recipient shows a
  message once by device and `id`.
- Later: SPQR (`spqr`), encrypted ratchet headers (`sealed-header`), per-device fan-out, MLS groups
  (`mls`). Group logs keep travelling inside chat/2 plaintexts as in v1.

## 5. mailbox/2 (service 4)

Store-and-forward with two hops: the sender's **forwarding relay** F is not the recipient's
**mailbox relay** M. F learns the sender and M; M learns F and a queue ID; neither learns both ends
(K7, K9).

### 5.1 Frames

| Type | Frame | Body | Max |
|---|---|---|---|
| 0x40 | QUEUE_CREATE | `{ uint64 req = 1; bytes queue = 2; bytes auth_key = 3; uint32 ttl = 4; bool public = 5; uint32 pow_bits = 6; bool kept = 7; }` | 128 |
| 0x41 | QUEUE_OK | `{ uint64 req = 1; uint64 expires = 2; }` | 32 |
| 0x42 | DEPOSIT | `{ uint64 req = 1; bytes queue = 2; bytes blob = 3; uint64 pow = 4; }` blob ≤ 65536 | 65664 |
| 0x43 | DEPOSITED | `{ uint64 req = 1; uint32 status = 2; bytes item = 3; }` 0 stored, 1 unknown-queue, 2 full, 3 too-large, 4 refused, 5 relay-unreachable, 6 pow-required | 48 |
| 0x44 | FETCH | `{ uint64 req = 1; bytes queue = 2; bytes after = 3; uint32 max = 4; uint32 wait = 5; bytes auth = 6; }` | 160 |
| 0x45 | ITEMS | `{ uint64 req = 1; repeated Item items = 2; bool more = 3; repeated bytes unknown = 4; }`, `Item { bytes id = 1; bytes blob = 2; uint64 stored = 3; }` | 1048576 |
| 0x46 | ACK | `{ uint64 req = 1; bytes queue = 2; repeated bytes ids = 3; bytes auth = 4; }` ≤ 100 IDs | 2048 |
| 0x47 | FORWARD | `{ uint64 req = 1; bytes relay = 2; bytes relay_card = 3; bytes sealed = 4; }` | 73728 |
| 0x48 | ERROR | `{ uint64 req = 1; uint32 code = 2; }` | 32 |
| 0x49 | FETCH_MANY | `{ uint64 req = 1; repeated QueueProof queues = 2; uint32 max = 3; uint32 wait = 4; }`, `QueueProof { bytes queue = 1; bytes after = 2; bytes auth = 3; }` | 12288 |

Timeouts: QUEUE_CREATE 10 s, DEPOSIT 10 s, FORWARD 20 s, FETCH and FETCH_MANY `wait` + 5 s, ACK 10 s.

**FETCH_MANY** reads up to **64** queues with one request and is answered with ITEMS, in which every
`Item` names its queue: `Item.queue = 4` (16 bytes; absent in the answer to FETCH). `wait` is at most
**30** s; a waiting request wakes on an item in any of its queues. `auth` of each queue is the FETCH
signature of that queue (§5.2, op 1) with the request number of the frame. A frame is malformed with 0
or more than 64 queues, the same queue twice, a queue ID that is not 16 bytes, no proof or one above
128 bytes, a cursor above 16 bytes, or `wait` above 120. A `wait` above 30 is for a reader in standby (wire.md 7.4):
the server holds it for up to 120 s.

**Unknown queues.** `repeated bytes unknown = 4` of ITEMS names every queue of the request that the
relay does not serve: it does not exist, has ended, or its proof does not verify (one answer for all
three). The other queues of the request are served as usual; a relay MUST NOT drop an unknown queue
silently. With an unknown queue in the request the relay answers without waiting; the owner drops or
creates that queue before it names it again. At most 64 IDs of 16 bytes, none twice, else the frame is
malformed. FETCH does not use the field.

**Refusals (AD20).** An **external sender** is one whose identity the relay cannot authenticate: a
first contact depositing into a public queue, or a sender hidden behind a forwarding relay. It is told
three refusals apart, so that a sender can act: `unknown-queue` (1: the address is gone), `full` (2:
wait and repeat) and a bad proof of work (6: missing or below the threshold; compute a new one).
Everything else is `DEPOSITED{status = 4}` (`refused`). This leaks nothing new: a queue ID is a random
16-byte value known only to those it was given to, and only they can ask about it. Status 3
(`too-large`) may be sent because the sender already knows the size of its own blob. `ERROR{0x100
pow-invalid}` stays on authenticated paths only.

| Condition | Wire status | External sender sees |
|---|---|---|
| stored | 0 `stored` | 0 |
| no such queue | 1 `unknown-queue` | 1 |
| queue full or over its quota | 2 `full` | 2 |
| blob over the limit | 3 `too-large` | 3 |
| policy or bad queue auth | 4 `refused` | 4 `refused` |
| proof of work below the threshold | `ERROR{0x100 pow-invalid}` | 6 |
| forwarding relay cannot reach the mailbox relay | 5 `relay-unreachable` | 4 `refused` |
| proof of work required but absent | 6 `pow-required` | 6 |

A relay of an earlier build answers 4 for all of them; a sender of an earlier build reads 1, 2 and 6 as
`refused`.

### 5.2 Queues

- A relay does not keep the node ID of a queue's owner: it keeps `HMAC-SHA256(local salt,
  "mailbox-owner" ‖ 0x00 ‖ node ID)`. The salt never leaves the relay.
- The recipient creates queues on its mailbox relays: random 16-byte `queue`, an Ed25519 `auth_key`
  per queue, `ttl` ≤ 30 days. Contacts learn `(M, queue)` inside end-to-end messages; a `public` queue
  is advertised in the `mailbox-hint/2` object for first contact.
- Queues rotate: a new private queue every `uniform(20, 28)` hours, announced to contacts; the old one
  is kept until drained plus 7 days.
- `auth` of FETCH and ACK: Ed25519 signature by the queue's `auth_key` over
  `"echofog/mailbox2/fetch-auth" ‖ sid(16) ‖ u8(op: 1 FETCH, 2 ACK) ‖ queue(16) ‖ u64(req)`. It is
  bound to the session, so it cannot be replayed elsewhere.
- **Kept queues** (`kept = true`) hold the full form of a short link ([objects.md](objects.md)
  §10.4). Only the node that created the queue deposits into it (anybody else is answered `refused`)
  and acknowledges (anybody else is refused as with a bad `auth`); whoever has the `auth_key` fetches.
  A relay that does not know the field makes an ordinary queue, where a holder of the link could also
  remove the card.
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
   **F is not M** while the sender has another forwarding relay at hand: F learns who writes, M to
   whom. Among the others F is of another operator than M where cards name one, else of another network
   (IPv4 /16, IPv6 /32), else any. **With no other relay** the envelope goes to M at once. When the
   others fail, the envelope is **not** handed to M in the same attempt: it waits, noted
   `single-hop-mail`, and is retried through the other and new relays, those not tried first. Only
   after 10 minutes of retries of that letter (counted anew when a relay not seen before appears or
   the retries stop for some minutes) does a later attempt hand it to M itself (M can make forwarders fail and
   must not get the sender's address by that alone). The sender keeps two mail relays of different
   networks connected, so that there is another forwarder.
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
   F returns 0, 1, 2, 3 and 6 unchanged and maps everything else to 4 (`refused`), including F's own
   `relay-unreachable` (5) (§5.1).
   F waits 15 s for M, short of the sender's 20 s, and answers 4 (`refused`) when M has said nothing by then.
   After 4 the sender tries one other forwarding relay, if it has one, and otherwise repeats later as usual.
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
  An anchor (a server that holds mail) takes 50 000 items and 512 MiB per node ID and day by default,
  and 1 000 000 items and 2 GiB in total; its operator may set other numbers.
- **A key costs nothing**, so the diversity-unit count holds on every path where M or F knows the peer's
  address. All sessions without a known address (those that came through a relay) together have the count of
  one unit. A listed anchor without a known address is not counted there: it cannot be made up.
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
| 0x49 | REACH_PROBE | A → R | `{ bytes addr = 1; bytes nonce = 2; }` addr as in PEER_ADDR, nonce 16 | 64 |
| 0x4a | REACH_ECHO | R → A, A → R | `{ bytes nonce = 1; }` | 32 |
| 0x4b | REACH_RESULT | R → A | `{ bytes node = 1; bytes addr = 2; bytes nonce = 3; bool ok = 4; uint64 time = 5; bytes sig = 6; }` | 192 |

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
- **Media as datagrams (feature `relay-datagram`, 0x0016).** The datagram circuit of mode 2 is how the
  media of a call or stream crosses a relay without the retransmission and the head-of-line wait of one
  ordered stream. It is optional and compatible: if either end, or the hop between a node and R, lacks
  the feature or datagrams, nothing is refused and everything stays on the stream circuit.
  - *Open (the end that dialed the stream circuit, A).* Over a hop with datagrams, A asks R for a mode-2
    circuit with the same rendezvous ID and `expect` and sends `DGRAM_ATTACH{path_id, cid, max_payload}`
    ([wire.md](wire.md) §8.7) on the control stream of its session with B, naming the relay path and the
    `cid` R drew. A retries the request up to 8 times, 250 ms apart, while B's session is not yet known to R.
  - *Answer (B).* B holds an INCOMING of mode 2 for at most 5 s, at most 8 at once, one per source node,
    and only for a node with which it has a live session that negotiated the feature. On `DGRAM_ATTACH`
    from that session naming a `cid` B holds, from the relay of the path named, B attaches the circuit to
    that path and replies with its own `DGRAM_ATTACH`. Any other frame (unknown `cid`, another relay, another
    session, `cid` 0) changes nothing and the circuit is never moved between sessions or paths.
  - *What proves the right.* Only the authenticated peer of the session can send `DGRAM_ATTACH`, and a
    circuit is attached only if R offered it through the relay of that very path: a third node can send
    neither. R itself accepts `RELAY_DGRAM` only from the two ends R paired. A forged `cid` costs no state.
  - *Use.* A side sends on the datagram circuit only after it holds the other's frame; it reads the
    datagram circuit and the stream circuit at the same time. When the datagram circuit ends it is
    detached and sending returns to the stream; the path lives on. Datagram sealing is bound to the
    path ID (AAD), so a datagram opens only on the path it was attached to. The media room is
    `min(own, peer max_payload) − 9`.
  - *Path change.* The datagram circuit travels on the session with R, which migrates by itself
    (`path-migration`). If the relay path is replaced (new circuit, renewal), the new path attaches
    its own datagram circuit; the old one ends with its path.
  - *No amplification.* R forwards one datagram for one datagram, never larger, and answers none.
  - *Queues.* At each sender datagrams wait at most 250 ms; older ones are dropped. A full queue drops
    the oldest datagram of the least important class: upper video layers, then the base layer, then
    audio. The class is a local hint (no wire field). R offers what it forwards to the carrier of the
    receiving session, and a node offers what it sends to the carrier of its session with R, so a loss
    does not leave the media under the window (mediaFloor).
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

**When.** Each side decides for itself, at the time of use. A side for which one of these fails asks
for no address, agrees to none and sends no datagram: its profile may send extra datagrams (`udp` is
not `blocked`, no `low_power`, not suspended); `call_route` is not `relay`; no proxy and no socket
opener of the application between the node and the network; neither anonymous nor guard mode; the
user's switch for direct connections is on; and the node has a country of its own. For D21 the own
country is the user's setting, else the platform's hint, else GeoIP of a public address of the node:
one that is on its interface or that two networks agree on (wire.md §7.2). **One report never
decides it**; "do not specify a country" means there is none. A node without a listener gives its
address to a contact the user keeps or a member of a shared space only, never to a blocked one, a
redeemer not yet accepted, or on an invitation. A node whose application states who may learn the
address holds to that with a listener too, also when it agrees to an exchange of addresses at the
relay: the caller is then the node the relay names in `INCOMING.source`, and a node it does not let
learn the address is answered with no agreement. Two conditions are about the peer: its country and
the route policy row for it, both by GeoIP of `PEER_ADDR`. They are decided when `PEER_ADDR` is
known, never before: asking for and agreeing to addresses do not depend on them (before it there is
no destination to ask the policy about). A side that may not punch answers a `PUNCH_OFFER` with an
empty one, `{nonce}` and nothing else, at most once per 30 s: the other side does not wait and does
not learn which condition failed.

1. A asks for addresses with `CONNECT{want_addr = true}`; B agrees with `ACCEPT{want_addr = true}`. Only
   then does R send `PEER_ADDR` with each end's observed public address to the other. A node keeps the
   `PEER_ADDR` of the newest circuit of the session, also of a circuit that only added a path
   (PATH_BIND). A session that runs relayed and has no direct path may ask later: either end, the one
   that accepted it too, opens one more circuit with `want_addr` on the personal pass the other gave
   it, binds it with PATH_BIND as a standby path and abandons it afterwards. It does so only towards a
   peer that may learn its address, when that peer's pass arrives, when the peer is added or accepted
   as a contact, and when a call with it starts; at most once a minute to a peer, with one more try
   after a refusal. The circuit that replaces a lost one asks by the rules of a first dial. An initiator
   that was waiting for an address looks again as soon as `PEER_ADDR` arrives.
2. Inside the end-to-end session, A (the session initiator) sends `PUNCH_OFFER{addrs, nonce, mask}`; B
   answers with its own `PUNCH_OFFER` with the same nonce. Each side accepts at most 4 targets from the
   other, and only addresses whose IP equals the IP in `PEER_ADDR` or appears in the peer's card;
   private (LAN) addresses only if both `PEER_ADDR` IPs are equal. Nothing else is ever a target (V4).
   A node knows its own `PEER_ADDR` IP as the relay that sent `PEER_ADDR` reports it (wire.md §7.2).
3. A measures the session RTT with PING, sends `PUNCH_SYNC{nonce}`, and starts after RTT/2; B starts on
   receipt of PUNCH_SYNC.
4. A, the noise3 initiator, sends fresh Init datagrams (wire.md §2.4) to each target using the `mask`
   of B's offer with the default shape profile; without `mask`, the noise3 key of B's peer card (a node
   that punches from its listener). B sends 3–6 junk datagrams shaped as STUN Binding Requests (about 90–110 bytes), `uniform(10, 40)` ms
   apart, to each of A's targets to open its NAT mapping, and accepts A's Inits on its punch socket or, if it
   punches from its listener, on its noise3 listener.
   A sends at most 24 datagrams per attempt.
5. The first noise3 flow that completes its inner QUIC handshake becomes a carrier; A sends `PATH_BIND`
   on its stream 0 ([wire.md](wire.md) §8.2). No new Noise handshake is needed.
6. Each attempt has 5 s; at most 2 attempts, then the session stays relayed and may try again after
   `uniform(90, 150)` s. PUNCH_OFFER at most once per 30 s per session. A leaves at least 32 s
   between its offers: B counts its 30 s from when it received the last one, and an offer with a
   quicker trip than the one before would get no answer. A node that holds a punched path watches it
   and starts a new round once the session has no direct path that may carry.
7. Symmetric NATs (birthday-style punching with many ports) use the feature `birthday-punch`, §6.4.1.
   Without it, or when it is not chosen, the steps above are the whole algorithm.
8. **A limit per target address.** A node makes at most 4 attempts at one target IP in any hour, for
   all its sessions together; each Init attempt of step 6 and each answer to a PUNCH_SYNC is one,
   whatever the number of ports. An address that has had its attempts gets no datagram; a node whose
   table of such addresses is full refuses new ones. A relay that lies in `PEER_ADDR` cannot make a
   node send to a victim more than this.

**The punch socket.** A node with no listener of its own punches from a noise3 endpoint that is **not
a listener**. It exists while the node may punch and is closed when a condition of "When" fails.

- **Port and key.** A random UDP port and a masking key of its own, new with every socket: never the
  device key or the contacts key, and never in a card, a link, a group record, the DHT or PEX. Port
  and key leave the node only in `PUNCH_OFFER`; a node offers `mask` only beside at least one address,
  and a refusal carries neither. A node with such a socket gives its address only to the peers a node
  without a listener may give it to (above). When one of those who learned them may no longer (removed
  or blocked), their paths on the socket are closed at once and new attempts use a new socket; the old
  one stays only for the other paths it carries.
- **Closed outside attempts.** An Init that would start a flow is looked at only from the IP of a
  target of an attempt that is running (any port); so is a successor Init for a flow that never carried
  data. The restart of an established flow from its own address (wire.md §2.6) stays. Anything else is
  dropped before public-key work.
- **Bind only.** The socket has an accept path of its own: the first frame of stream 0 MUST be
  `PATH_BIND` of a live session with a peer of the attempt that is running against the carrier's
  address. A handshake or anything else closes the carrier silently.
- **Candidates**, at most 4: the IP the relay of `PEER_ADDR` reports (wire.md §7.2) with the port of
  the socket; with a router mapping (UPnP, NAT-PMP, PCP) of that port, the mapped port with the same
  IP, only when the mapping's external IP equals it; up to 2 private addresses with the port of the
  socket, **only** when that IP equals the IP in the peer's `PEER_ADDR` (both behind one NAT); and the
  node's public address (§7.2 of wire.md) with the port of the socket, when it has one. Private
  addresses are those of real interfaces, not of a tunnel, a VPN or a virtual machine. A mapping is
  asked for only while the socket exists, with a short lifetime, and removed with it; it goes into no
  card.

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

**Datagrams.** Every punching datagram is a junk datagram (`uniform(32, 256)` bytes of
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
or anonymous mode; traffic goes through a proxy; the profile flag `birthday` is off
([platforms.md](platforms.md) §2); or the node was not allowed to birthday-punch by a switch of its
own. **That switch is off by default and an application MUST NOT turn it on by wiring hole
punching:** without it the node does not offer the feature, whatever its profile or its configured
features say, and has no birthday machinery for any session.

**Reports.** The node counts birthday attempts and successes in the connection report; the report
carries counts only, never an address or port of a peer.

**Security notes.** The sender's cost is bounded by the limits above; a peer cannot raise it by
offering a wide range (the spray budget is fixed) and the target IP can never be chosen by the peer
(step 2), so the spray cannot be pointed at a third party (V4). The ports in an offer are visible to
the peer only (end-to-end session). The packets look like step 4's junk, which they already are on
every noise3 path.

### 6.5 Limits

Relay side: 16 circuits per session, 32 per source IP, 200 in total; idle 5 minutes; 4 GiB per
circuit; 16 GiB per peer per day, and three times that per source address (IPv6: /64) whatever keys come
from it, all ends without a known address together; 50 Mbit/s per peer; 256 registered rendezvous IDs per node.
An anchor (a server that relays) takes 256 circuits per session and 2048 in total by default, since a
node that many write to is reached through it by all of them at once and still takes at most an
eighth; its operator may set other numbers.

Datagram circuits are counted apart: at most 2 per pair of nodes (`PerPairDgram`), beside the two
stream circuits, still within the per-session, per-IP and total numbers above. Datagrams count
against the sender's rate bucket (50 Mbit/s), the per-circuit and the per-day bytes; one over the limit
is dropped, not queued. The hub of a node queues at most 256 datagrams per circuit and counts drops.

Later: relay as a QUIC-level path ("relay is a path"), multi-hop circuits, paid relaying.

### 6.6 Reachability probe

A node asks a relay it holds a session with whether it can be reached from outside (OBSERVED_ADDR,
[wire.md](wire.md) §7.2, tells it its address, not whether the port is open).

1. A sends `REACH_PROBE{addr, nonce}` on a stream of its own, nonce random.
2. R refuses (stream reset, `refused`) unless addr is a public address with a port and its IP equals
   the IP R sees A at on this session. It refuses with `overloaded` when it has probed A in the last
   10 minutes or serves 4 probes at once: A may ask again later, and learns nothing of its address.
   A keeps a probe that passed for 15 minutes and asks nobody again about the same address in that
   time. R MUST NOT dial any other address: the probe is not a way to make a relay send packets
   to third parties or into its own network.
3. R opens a new session to A's device at addr over noise3, keyed by the card of A's session, sends
   `REACH_ECHO{nonce}` on a stream of that session and waits for A to return it; 10 s in all. A
   answers only a nonce of a probe of its own that is waiting.
4. R answers `REACH_RESULT{node, addr, nonce, ok, time}` on the stream of step 1, signed with R's
   device key (the key of R's card) over `"echofog/relay2/reach-result" || 0x00 ||` fields 1–5 as
   encoded. A accepts it only with a valid signature, its own addr and nonce, and a time within the
   clock tolerance.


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
- The VAD state of a constant voice carries `pad` (bytes, zeros) so that the encoded message is one
  size whatever it says: `pad` is 8 bytes, less 2 when `speaking` is true and 5 when `audio_db` is not
  zero. Receivers ignore it. A variable-bitrate voice sends none.
- A join signal carries the joiner's **per-call** media signing key (a fresh Ed25519 key per call,
  not per join) and a fresh 16-byte `join_salt`. A rejoin in the same call reuses the call's signing
  key; the new `join_salt` still gives a new encryption key (§9.2).
- A join to a call with a door carries a signed **door ticket** (§9.4.5) in the optional member
  `ticket`, and a member that can coordinate such a call says so in `door_v`; calls without a door
  never read either.
- `msg_id = 0` is invalid: a signal that carries it is dropped, not deduplicated. The receiver drops it before
  the signature check.
- A signed (forwarded) signal whose `timestamp` is more than 10 minutes from the receiver's corrected clock is
  dropped. Anybody on its way could keep it and send it again later, and the window of `msg_id` is 30 s. A join
  is checked by the same width by its own rules.
- Within that width a forwarded signal is taken once: the receiver keeps a hash of the signed body for as long as the
  signal would be taken, in a bounded memory that gives up the oldest. A join played back is refused by the join rules.
- A claim of the lead (`room_sync`, coordinator election, tree manifest, coordinator heartbeat) is taken only from
  a peer the call knows as a participant, and in a call with a door from an account the group log lets speak in the
  room (the coordinator the receiver follows is exempt); from a coordinator other than the receiver's own it may move
  an admitted member's epoch at most 1024 ahead (SEC-CALL-2, security.md §4.26).
- A claim from another coordinator is not taken while the receiver's own is heard (SEC-CALL-3). A member that was
  admitted takes it only after its coordinator has been silent for half the coordinator watchdog's wait plus
  `min(r, 3)` election waits, `r` being the claimant's place among the standbys of the manifest the member holds
  (3 for a claimant not listed). A coordinator that left is silent at once. It probes its coordinator from a quarter
  of the watchdog's wait. Exception: in a stage whose coordinator names no signer, a member that can sign.
- A coordinator with members counts another half as `min(members it claims, members this coordinator lost)` and
  yields only if that is more than its own members, or equal and the claim wins by epoch and device ID. An election
  claims no members, and neither does a claimant that is still a member of this coordinator, until it is dropped
  for silence. A coordinator alone in its call judges by epoch and ID as before.
- **Handover.** `coordinator_election` whose `peer` differs from the sender is taken only from the coordinator the
  receiver follows: the receiver moves to `peer` at the signal's `epoch` (at most 1024 ahead) and joins it. A
  coordinator that yields floods it to its members before it goes. A handover is taken once in a call, and not if
  its signed `timestamp` is older than that of a signal of the lead the receiver took from the same coordinator.
  `peer` equal to the sender stays an election.
- Bounds kept by the coordinator and the members: at most 8 streams and 8 stream announcements per broadcaster, at
  most 64 members in a call without a door (a call with a door has its 64 seats, §9.4.6). Past a bound the request
  is dropped and counted; the sender is not disconnected.
- Timestamps and the replay windows of call signals use the **corrected** clock — the offset of
  [handshake.md](handshake.md) §7 — not the raw clock. The handshake and card checks keep using the
  raw clock; only call signalling applies the offset.
- `CALL_SIGNAL` datagrams duplicate lossy signals (NACK, reports) for low latency. Timeout for
  request-like signals: 2 s.
- `ref_invalidate` is a hop-local, lossy signal (also sent as a `CALL_SIGNAL` datagram, ≤ 200 bytes) from a child
  to its parent on the stream's tree; from anyone else it is dropped. A viewer sends at most one per stream per
  100 ms and 3 per loss, repeating no sooner than `max(RTT, 50 ms)`. A node accepts at most 4 per second per child
  per stream. A relay passes the oldest `after_ts` of its children up, at most once per 100 ms. The broadcaster
  ignores a request already covered by a recovery frame sent after `seen_ts` and answers one it cannot serve with a
  keyframe, within the keyframe limits. `after_ts`/`base_ts` compare as RFC 3550 timestamps (wrapping); one further
  than 2 s behind the newest is "cannot serve". A sender asks only for a stream announced with `ref_recovery`, and
  falls back to `keyframe_request` when no recovery frame arrives in time. A recovery frame carries in each of its
  RTP packets, inside the sealed unit, header extension element 11 (4 bytes, `base_ts`): it refers to no picture
  newer than that.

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
  The ceiling is an upper bound, not a promise of the path (STREAM-FIX-1): a carrier takes datagrams up to
  its own limit (a noise3 carrier at the default 1172-byte outer ceiling takes inner datagrams of 1064 bytes,
  §2.4 of `wire.md`), and a sender cuts fragments to the lowest of 1232 and what the paths it sends on take
  now. A datagram over that limit is refused at the send, never handed to a carrier that would drop it. The
  limit comes from the sender's own transport state and can only be lowered by the peer; a sender never
  cuts below 600 bytes, and refuses what does not fit a narrower path. The wire format is unchanged.

#### Interim v1 media: stream video parity

Until media v3 is connected (§9.3, interim v1 media), stream video is repaired by Reed-Solomon parity in v1 media
packets of `kind` **0x07**. The v1 kinds 0x05 and 0x06 (XOR parities) are not sent and not read; a node that does not
know 0x07 drops it as malformed, which costs it only the repair.

- **Block.** Whole units of one layer class of one stream: at most 48 data fragments `k` in at most 7 runs, at most
  16 parities `m`. A unit is never split between blocks. A sender closes a block at the end of a picture (RTP marker
  or a new timestamp), when the next unit would not fit, or after 100 ms.
- **Header.** As any v1 media packet: `seq` = the block's first unit, `frag_idx` = parity number `j` (0 … `m`−1),
  `frag_count` = `m`, `broadcaster` and `stream_id` of the stream.
- **Payload.** `[class:1][r:1]`, then `r` × `[Δseq:1][units:1][frags_per_unit:1]`, then the parity shard. `class`: 0 key
  pictures, the base layer and unlayered video, 1 the middle layer, 2 the layers above. A run names `units` units
  from `seq`+`Δseq` on, each of `frags_per_unit` fragments, all of them. The first `Δseq` is 0, runs ascend and do not
  overlap, 1 ≤ `r` ≤ 7, `k` ≤ 48.
- **Shards.** The data shard of a fragment is `[ts:4][len:2][ciphertext]` (its header timestamp, the length of its
  sealed payload, the payload), padded with zeros to the longest of the block; the parity shard has that length.
  Data fragments are numbered `i` = 0 … `k`−1 in the order of the runs. Arithmetic is in GF(256) with the polynomial
  0x11D; parity `j` is the sum over `i` of shard `i` times 1/(`j` ⊕ (128+`i`)). Any `k` of the `k`+`m` give the block.
- **Share.** A tenth of the block's fragments, rounded up, at least one (fixed for now).
- **Receivers.** A parity is taken only from the node's current feeder on the stream's tree, and only if its
  `broadcaster` is the stream's. It is not authenticated by itself: the first copy of a (`block`, `j`) is kept, and a
  rebuilt fragment is treated as one that came from the parity's sender, authenticated with its unit before it is
  relayed or played; one that does not authenticate waits for the real fragment.
- **Relays** forward a parity to their children unchanged, leaving out the classes a child does not get, and repair
  for themselves with it.
- **Feedback.** `ViewerFeedback.first_loss` (call.proto, field 6; a share, 0 … 1) is the share of video units that did
  not come the first time: completed with a fragment rebuilt from parity, or asked for again, each unit once. `loss`
  keeps its meaning (units asked for). A receiver clamps both to 0 … 1; a node that does not send the field reports 0.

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
  **Exception:** a call with a door (§9.4) has no epoch 0 derived from the room secret; its epoch 0 is a
  random secret drawn by the starter (§9.4.9).
  On every join, leave or kick the coordinator draws a new random epoch secret, sends it to each
  participant over its end-to-end session, and switches `uniform(1.5, 2.5)` s later; a kicked member
  never receives it.
  After the first new epoch a receiver opens units under the epoch 0 key for at most 11 s (the coordinator
  holds a switch for at most 10 s while members confirm). A participant that gave no key exchange key gets no
  new epoch; nobody is sent back to epoch 0 for it.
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
to them. This section replaces the door of MSG-KNOCK-1, which was never released; its members `n`, `w`,
`t` and the kind `rcfg` as a door message do not exist (`t` belongs to a throw, MSG-FUN-7; `rcfg` exists
in [call-events.md](call-events.md) §5 as the carrier of **room switches**, and the door is not a switch,
§9.4.4).

The door adds **no frame and no byte** to the media wire. It adds optional members to things that exist:
the call announcement (an application message over chat/2, metadata prefix `fogcall2:`), the call's join
signal (§9.1), two call-layer signals between a knocker and the coordinator (§9.4.5) and the
coordinator's signed tree manifest. The 0.3.x call layer is a different code lineage from call/2; §9.4.13
says what it must carry. Vectors: `vectors/door.json`. Threats and the test that closes each:
[door-threats.md](door-threats.md).

#### 9.4.1 Rules

1. **Inside means seated.** A person is inside a call with a door only if the coordinator *seated* them:
   it took a verified ticket (§9.4.5) and issued them the current media key (§9.3). The seat table of the
   coordinator is the only record of who is inside. A keep-alive (`alive`), a `call` announcement, a
   heartbeat, a tree manifest from somebody else, a card, a chat message, a `door_v` in a profile — none
   of these puts anyone inside, and none gives a right at the door.
2. **Who opens.** In 0.3.x only two kinds of person open the door: the **starter** of the call and a
   **moderator of the group** (the right `Manage` of the group, as the coordinator's own copy of the
   group log shows it). A person already inside does not open the door for others. The mode "any member
   opens" is a separate later specification and has no field here. A coordinator that does not hold a
   copy of the group log refuses every ticket of a moderator, so only the starter opens (decided
   2026-11-15).
3. **Opening is a signed ticket for a challenge.** The permission to enter is one signed record (§9.4.5)
   that names the call, the person's call-layer peer, the opener, and a **challenge the coordinator itself
   issued to that peer a moment ago**. The coordinator verifies it; a ticket for a challenge it did not
   issue, or issued more than 30 s ago by its own clock, is a refusal. No clock of the opener or of the
   knocker takes part in any check.
4. **The door lives as long as the call.** It is a property of the call, set by the starter when the call
   is made and never changed. Leaving, a kick and the end of the call remove the seat; coming back is a
   new knock. Nothing about a door is stored after the call.
5. **Refusals are indistinguishable.** Every refusal is silence (§9.4.8).
6. **The receiver judges.** Rates, sizes and who may do what are checked by the node that receives, and
   what a modified sender sends beyond them is dropped (§9.4.7).
7. **Rights are read at every use.** Membership of the group and the right `Manage` are read from the
   coordinator's copy of the group log **at every ticket** and **whenever the group log changes**: a seat
   whose person is no longer a member of the group (or may no longer speak in the room) is removed at once
   (§9.4.6), and a ticket signed by someone who is not, now, the starter-and-member or a moderator is a
   refusal (decided 2026-11-15, finding 7).

#### 9.4.2 Terms

| Term | Meaning |
|---|---|
| starter | the member whose `call` announcement made the call; the first coordinator |
| opener | the starter or a moderator who signs a ticket |
| knocker | the member who asks to enter |
| peer | the call layer's peer of a member: its **device ID** (§9.1, the `d` of the announcement) |
| coordinator | the call layer's coordinator of the media of the call (§9.1, §9.3); it may change (§9.4.6) |
| seat | the coordinator's record that a peer is inside, with the media key issued to it |
| challenge | 16 random bytes the coordinator issues to one peer, valid once for 30 s of the coordinator's clock |

#### 9.4.3 The call id of a call with a door

A call with a door has a **bound call id** with a form nobody can mistake for an id of another kind:

```
c = "d1." ‖ hex(SHA-256("echofog/call2/door-id" ‖ starter_node(32) ‖ lp8(group) ‖ lp8(room) ‖ salt(16)))
```

It is 67 characters. `lp8` is one length byte (at most 64) and the bytes; `room` is empty for the group's
own call; `salt` is 16 bytes from the operating system's CSPRNG that the starter draws for every new call
and announces (`sl`); a client that cannot draw from a CSPRNG starts no door call. The id commits to the
starter: **only the starter's announcement can carry it**.

- **The form is the rule.** An announcement whose `c` begins with `d1.` is a door call. It **must** carry
  `dv = 1`, `f` and `sl` (and `d`), and the reader recomputes the id from the sender's node ID, `g`, `r`
  and `sl`; if any member is missing, or the id differs, the announcement is **dropped whole**. An
  announcement without the `d1.` form but with `dv` is dropped too (a door call has the bound id or it is
  not a door call). So a record under a `d1.` id is always a door call with a proved starter, and a record
  under any other id never is.
- **One id, one record.** A node keeps for an id the first announcement it accepted; a later `call` for
  the same id is a repeat (it changes nothing but the liveness) and never replaces `d`, `f`, `sl` or the
  door flag. There is no second record, no shadow and no take-over of somebody else's call.
- **Salt is unique by being random.** A starter that wants a new call in the same room draws a new salt;
  two calls with the same id are, by construction, the same call. A weak salt harms only the starter's own
  call.
- **Sizes are checked where the room is made.** A group or room name longer than 64 bytes makes no door
  call (the starter's client refuses at the creation of the room, and again at the call); nothing is
  truncated, because a truncated name would give two rooms one id.
- The invite secret of the room is no longer the call id; a call with a door does not use the invite's
  key for media at all (§9.4.9), and the invite's proof carries no authority for entry.

A call without a door keeps its id as before.

#### 9.4.4 Messages

All are application messages over chat/2 inside the group, JSON, `v = 1`, kinds as below; unknown
members are ignored and unknown kinds dropped. `g`, `r`, `c` are as in the call announcement.

| Kind | From → to | Members (besides `v`, `k`, `g`, `r`, `c`) |
|---|---|---|
| `call` | starter → group | `d` coordinator peer, `f` starter node ID (must equal the sender), `dv = 1`, `sl` salt (hex, 16 bytes). Without `dv` it is a call as before |
| `alive` | any in the call → group | as before; for a door call **must repeat `f`, `sl`, `dv`** and carries `d` as in §9.4.4a; **liveness only**, never a seat |
| `leave`, `end` | as before | as before |
| `knock` | knocker → the openers only (§9.4.7) | `kp` the knocker's peer (hex device ID), `ch` the challenges (hex: 32 characters for one challenge alone, or 96 characters for each of up to **four** offers, each the issuer's device ID (32 bytes) followed by its challenge (16 bytes)) |
| `knockcancel` | knocker → the openers only | none: the knocker takes its knock back |
| `admit` | opener → knocker only | `tk` the ticket (base64url without padding, at most 540 characters) |

**Registry entries.** The members and kinds of the door are entered in [call-events.md](call-events.md):
the members `dv sl kp ch tk` and the exact-key rule in its §1, the kinds `knock`, `knockcancel`, `admit`
(**door kinds**, neither lifecycle kinds nor registry types) with decoder, size, rate, who, switch, journal
and screen event in its §2.1, the reserved names `door` and `knock` in its §5, and the never-in-the-log test
in its §7. Taken there and never used by the door: `v k g r c o d f t p x s e`, the kinds `rcfg`, `tcfg`;
the members `n`, `w` of MSG-KNOCK-1 are not entered. For a call with a door the set of "members in the
call" of call-events.md §2 is **presence for display only** and is never the set of people who are inside
(§9.4.1). Test: `TestDoorKindsAreInTheRegistry`, `TestDoorKindsNeverReachTheLog`.

| Member | Type | Used by | Limit |
|---|---|---|---|
| `dv` | number | `call`, `alive` | the door's version, 1; absent: no door |
| `sl` | string | `call`, `alive` | 32 hex characters (the 16-byte salt of §9.4.3) |
| `kp` | string | `knock` | 64 hex characters (the knocker's device ID) |
| `ch` | string | `knock` | 32 hex characters, or 96 per offer, at most 4 offers (§9.4.4a, §9.4.5) |
| `tk` | string | `admit` | base64url without padding, at most 540 characters (the largest ticket, 380 bytes, is 507) |

An `admit` is the largest door message: its whole `metadata` stays under the 1024 bytes of
call-events.md §1 with the longest group, room and call id the door allows (§9.4.3, vectors); a message
above the limit is dropped before it is parsed, and the knocker's wait ends by the timer (§9.4.8).

- **One `admit` per challenge.** The opener signs one ticket for each challenge in the knock and sends each in its
  own `admit` (a ticket is up to 507 characters: two do not fit one message). An opener that is in the call (it
  knows its coordinator from the call layer) signs only for the offer whose issuer is that coordinator; one that is
  not signs for all. A knocker takes an `admit` only if the ticket's challenge is one of the offers in its own
  knock, and hands each ticket to the call layer, which sends the join **to the device that issued that
  challenge** and to no other.
- **There is no `deny` for the pilot.** A refusal is silence (§9.4.8). The room's setting "knock first" is
  only the default the **starter's client** reads when it makes a call; it is a convenience of the
  starter's client, never an input of any check, and it changes no call that is going on.
- **The door is not a room switch.** The names `door` and `knock` are **reserved**: they are never a name
  in `s` of a call announcement or in an `rcfg`, and a reader drops such a name. The rule of call-events.md
  §5 that a moderator sets switches ("Manage only") applies to switches and does **not** override "the door
  does not change" (§9.4.1 rule 4): nothing a moderator sends changes the door of a call that is going on.
- `admit` is sent to the knocker alone (a direct chat/2 message); the group does not see the ticket.

##### 9.4.4a Where the coordinator is found

`d`, the peer the knocker asks, is the one member that a lying announcement could point away from the
coordinator, and a coordinator that has just changed is announced only by the next `alive` (up to about 45
s). So the knocker does not follow one claim; it asks a **set**:

- **Candidates.** All **distinct devices that named themselves as `d` in their own `alive`** in the last
  90 s, plus the `d` of the starter's `call` and the `d` of the newest signed manifest the knocker holds (a
  returning member only). A device named by someone else's `alive` is not a candidate.
- **Order and rounds.** The candidates that equal the starter's `d` or the manifest's `d` first, then the
  others newest first. The knocker sends `door_ask` to **up to 4 candidates at once** (parallel, each with
  its own origin-signed ask), waits 3 s, and goes on to the next 4, **at most 3 rounds (12 candidates)**,
  and **keeps every valid `door_challenge` that comes in the first 3 s after the first one, up to four** (§9.4.5:
  each names the knocker's peer and the call and comes from a device that was asked). The knock carries all of
  them with their issuers (§9.4.4); the coordinator is **not** chosen from the answers, because an asked device
  that is no coordinator may answer too, with a challenge of its own invention, and the knocker cannot tell.
  The call layer's coordinator is the device that answers a join with the room's own signals (the key, the room
  sync), not the device that answered an ask. A device that is not the coordinator is silent (§9.4.8), so only the real
  coordinator answers; the others cost the knocker nothing but time.
- **Verifiable answer.** The `door_challenge` carries the coordinator's **device public key `dk`** (33 bytes,
  the `akey` of objects.md §1) with the signature of §9.4.5; the knocker checks `SHA-256(dk) = d` of the
  peer it asked (`device_id = SHA-256(akey)`, objects.md §1) before it checks the signature, so no key but
  the asked device's can answer.
- **Why this is enough.** A flood of `alive` from one member, however fast, adds **one** candidate (its
  device); it cannot push the real coordinator out of the set unless 12 or more devices of colluding
  members name themselves (residual R9; a false answer costs no entry any more, since the knock carries every answer), and it never gives a seat, because the seat is the coordinator's
  (the candidate who answers must also be the one the knocker's group log shows as seated-capable at the
  opener). Test: `TestDoorFloodOfAliveCannotHideTheRealCoordinator`.

#### 9.4.5 The challenge and the ticket

**Why a challenge.** The system gives a node no clock agreement better than the corrected clock of §9.1,
whose skew is not bounded to seconds, and the coordinator may change within the life of a ticket. So **no
ticket carries a time**: the term of a ticket is the life of a challenge that the checking node itself
issued and counts on its own clock.

**Ask.** The knocker sends the coordinator the call-layer signal `door_ask` (call id, its peer), **signed by
its origin exactly as a join is** (the session's peer, or the signer of a relayed signal, §9.1), so a relay
cannot invent or replay it for another peer. The coordinator answers `door_challenge` (call id, the
asker's peer, `ch`) **only if** the call is a door call it coordinates, the asker's authenticated origin is
the peer named, and the limits below hold; otherwise it is silent (§9.4.8). The answer travels over the
asker's end-to-end session, or, when relayed, **signed by the coordinator's device key over (call id, peer,
`ch`)**, and the knocker accepts only an answer that names its own peer and the call it asked about; a relay
that forges or swaps an answer fails the signature (it could only drop it: the knock then times out).
`ch` is 16 bytes from the CSPRNG. A challenge is valid for **30 s** counted from its issue on the
coordinator's monotonic clock, and is **one-shot**: it is removed the first time a join presents it, whether
or not the rest of the check holds. The table is memory only.

- **Membership at Ask.** If the coordinator holds a copy of the group log, it answers only an asker whose
  account is a member of the group that may speak in the room. If it holds **no** copy (after a change of
  coordinator, or a member who joined recently), it cannot judge membership: it answers by the limits alone,
  and the **opener** is the judge (the starter reads the knock against its own log, §9.4.7), because without
  the log only the starter's ticket is taken (steps 6 and 7). One rule for every place: *no copy of the log
  means that only the starter opens, a moderator's ticket is a refusal, and Ask is answered without a
  membership check*; a person who is not a member cannot be let in by the starter, who checks.
- **Limits of Ask (anti-exhaustion).** The key is the **account** (the node ID), not the device. **At most 2
  challenges outstanding per account**, and **one `door_ask` per device per 5 s** (more are silence and
  create no state); a new ask from an account that holds 2 replaces its **oldest** one. The table holds at
  most 64; when it is full, a new ask evicts the oldest challenge of **the account that holds the most**
  (ties: the oldest overall), so a member with many devices, or colluding members, can hold at most 2
  entries each and can never push an honest knocker out.

**Knock.** The knocker then sends `knock` with `kp` and `ch` to the openers (§9.4.7). An opener signs:

```
ticket = "EFDT" ‖ ver(1) ‖ lp8(call_id) ‖ lp8(group) ‖ lp8(room)
       ‖ peer(32) ‖ knocker_node(32) ‖ opener_akey(33) ‖ challenge(16) ‖ sig(64)
sig    = Ed25519(opener key, "echofog/call2/door-ticket" ‖ every byte of the ticket before sig)
```

`ver` is 1. `opener_akey` is the opener's account key (objects.md §1, with its type byte); the opener's node
ID is `SHA-256(opener_akey)`. A ticket is at most 400 bytes (the largest is 380; the vector's is 265) and
has no trailing byte. It has no time member. The opener does not know whether `ch` is real; the
coordinator does.

The knocker puts the ticket into its **join signal** as the optional member `ticket` (§9.4.13 for the v1
JSON form; in the call/2 `CallSignal` an optional bytes member `door_ticket`, whose number is taken from the
registry with the other new members). A join without a ticket to a call with a door is refused, unless it
is a return within the grace of §9.4.6 or the idempotent join of a seated peer.

**The coordinator verifies, in this order, and a failure of any step is a refusal:**

1. length ≤ 400, magic, `ver = 1`, every length byte within its limit (call id ≤ 67, group and room ≤
   64), no trailing byte;
2. `call_id`, `group` and `room` are those of this call;
3. `peer` is the **authenticated origin** of the join signal (§9.1: the session's peer, or the signer of a
   relayed join) and `knocker_node` is the node ID of that peer's account. Only the peer itself can reach
   step 4 with its own challenge, so nobody else can burn it;
4. `(peer, challenge)` is an **outstanding** challenge of this coordinator: it is looked up **and removed
   in the same critical section that seats the peer** (§9.4.6, atomicity), so two joins carrying the same
   ticket at the same time seat one peer at most;
5. the challenge is not older than 30 s on the coordinator's clock;
6. the knocker's account is, now, a member of the group that may speak in the room (**skipped** when the
   coordinator holds no copy of the group log, see Ask);
7. the opener's node ID is the **starter** (the node ID the call id commits to) and still a member of the
   group, or a node that holds `Manage` in the group, both by the coordinator's own copy of the group log;
   a coordinator that holds **no** copy takes the **starter's** ticket (by the id, with no membership check)
   and refuses every moderator's ticket;
8. the signature verifies under `opener_akey`, and `opener_akey` has type byte 1.

The signature is checked last so that cheap checks bound the work an attacker can cause. There is **no
nonce table**: the one-shot challenge is the whole of replay protection, and a new coordinator has issued
none of the old coordinator's challenges, so it can take tickets at once and has nothing to forget (§9.4.6).
Tickets bind the challenge, so two openers answering the same knock produce two tickets for the same
challenge; the first join seats the peer and removes the challenge, the second finds no challenge and is
the idempotent join of a peer that is already seated (§9.4.6). The ticket cannot be recalled, but it
cannot outlive its challenge: **30 s after the issue is the longest the door stays open for it**, on the
coordinator's clock, whatever any other clock says.

#### 9.4.6 The coordinator

- **Seats and keys.** In a call with a door the members of the call layer are exactly the seats. A peer
  that is not seated is not a member for any purpose: it receives no key, no manifest, no relayed unit,
  and its heartbeats do not add it. The media key is random from the first seat and changes on every
  join, leave and kick (§9.3); the invite's key is never used.
- **Trees and bridges.** Only seated peers are placed in the tree or in a bridge, only seated peers
  receive the key, and a node relays or bridges **only to the children the signed manifest lists for it**.
  A relay that is asked to serve a peer that is not its listed child serves nothing (`TestDoorRelayServesOnlyManifestChildren`).
- **Idempotent join.** A join from a peer that is already seated and carries the **same** per-call media
  signing key changes nothing and needs no ticket. A join from a seated peer with a **different** per-call
  key is refused in silence and the old seat stays: a changed key is a different person or a hijack, and
  the seated one keeps its place and its key.
- **Atomic check and take.** Looking up the challenge, removing it, checking the seat limit and creating
  the seat happen under one lock (or one serialised step); a test that sends the same ticket from two
  goroutines gets one seat.
- **Leave, kick, end, and loss of the group.** An explicit `leave`, a kick and the end of the call remove
  the seat at once; a new join needs a new ticket. When the coordinator's group log shows that a seated
  person is no longer a member of the group or may no longer speak in the room, the seat is removed in the
  same step and the key rotates (rule 7).
- **Silence is not leaving.** A peer that stops answering for the call layer's dead-peer timeout is
  dropped from the tree (as today) but its seat is kept for a **return grace of 60 s**: a join from the
  same authenticated peer inside the grace is admitted without a ticket (this is what a reconnect needs,
  RECONNECT-1). After the grace, or after an explicit leave or kick, the seat is gone.
- **Limits.** One join with a ticket per peer per 2 s; a peer that sends 8 refused joins in 60 s is
  ignored for the next 60 s; **at most 64 seats**: the 65th ticket join is refused like any refusal (silence on the wire, reason `full` in tests; its challenge is taken), and an opener whose node holds the seats is told that the room is full instead of sending a ticket that cannot seat (the screen says "Комната заполнена"). 64 is the size of every list of the manifest, so the manifest of a full room is at most 7052 bytes. A join that is a
  **relayed repeat of a message already seen** (same `msg_id`) counts for neither limit, so an observer
  that replays a relayed join cannot use the 8-refusals rule against its owner; where the call layer has no
  `msg_id` the replay can burn that rule and this is a residual risk (R10).
- **The manifest and a change of coordinator.** The tree manifest the coordinator signs carries the door:
  `door = 1`, the starter's node ID, the `salt`, the `epoch`, a sequence number, the **seats** (peer and a
  fingerprint of its per-call media key), the **removed** (a journal of peers that were kicked or left, each
  with the seconds since, kept 120 s) and the **grace** (peers whose seat is in its return grace, each
  with the seconds left). The coordinator signs and floods a new manifest **before** it acts on a leave, a
  kick or a drop; a removal that no signed manifest records does not bind a successor.
  The **candidates** are the seats of the newest signed manifest that the surviving members hold (the
  coordinator's own table is gone with it), who announce door support (`door_v ≥ 1`) **and hold a copy of
  the group log**; the choice is deterministic: the candidate with the **highest manifest `seq` it holds**,
  ties by the lowest peer ID, so the one chosen is the one that has seen the latest kick. **The election signal carries what the choice needs:** each surviving candidate
  announces, in the call layer's coordinator-election signal, the **`seq` of the newest signed manifest it
  holds**, whether it **holds a copy of the group log**, and `door_v`. A chooser counts over the signals
  received within **3 s** of the loss of the coordinator, ignores a sender that is not a seat of the newest
  manifest *it* holds, ignores one without a log copy or without `door_v ≥ 1`, and picks the highest
  announced `seq`, ties by the lowest peer ID. A candidate that learns of a higher `seq` than its own
  yields; a candidate that is chosen sends its `alive` at once (below). Test:
  `TestDoorElectionUsesTheAnnouncedSeqs` (two nodes with different views of who announced pick the same
  coordinator once they have the same signals; a sender outside the seats is ignored). When no candidate
  is left the call ends (fail closed). The new coordinator **sends `alive` naming itself as `d` at once**
  (and a manifest), so that a knocker that was never seated finds it without waiting 45 s. A new coordinator adopts the seats,
  the removed journal and the grace entries of the newest signed manifest it holds (the grace seconds
  minus the time since it received it), **drops every seat that is also in the removed journal**, and
  **at once rotates the epoch** (§9.3), sending the new key only to the adopted seats; a **seat** that does
  not acknowledge the new key within `kxWait` (10 s) is removed; **grace entries are exempt** (they are
  silent by definition and keep their grace seconds). So a stale manifest cannot bring back a
  kicked peer, the key a kicked peer may have kept is never reused, and a peer in its grace can return
  to the new coordinator without a ticket. A peer that is in no manifest needs a ticket and a challenge
  from the new coordinator, which can issue them immediately (§9.4.5): there is no quiet window.
- **Door is immutable.** `door` in the manifest and `dv` in the announcement never change during a call.
  A coordinator that reads `dv` or `door` of a value it does not know treats the door as **on**.

**Implementation note, 0.3.x (v1 call layer).** The election itself is the call layer's: every survivor derives
the same winner from the voice manifest's standby list, and only the winner announces itself, so no `seq`
needs to be exchanged to agree. What the door adds is a **filter on the candidates**: a survivor counts only
the seats of the newest door manifest it holds that no journal names, and counts itself only if it knows doors
and holds a copy of the group log; with no manifest nobody qualifies and the call stalls (fail closed). The
door manifest is its own flooded signal (`door_manifest`), signed by the coordinator's device key and carried as
`blob = bytes ‖ signature` with the key `key` (its hash is the sender's ID); a node takes only a newer `seq`.
The new coordinator restores the seats, the journal and the graces from the newest manifest it holds, adds the
members it knows that no manifest lists, rotates the epoch (the call layer's takeover already does) and
announces itself at once. The `seq`-announcing election signal of the text above is **not implemented in 0.3.x** and is left
for a later version (see R15 of door-threats.md): a survivor with an older manifest counts a different candidate
set and follows the winner's announcement as in any election.

#### 9.4.7 Knocks: the receiver judges

A knock goes **only to the people who may act on it**: the **starter**, the **coordinator** and the
**moderators** of the group by the knocker's copy of the group log, at most **8** nodes (the starter and
the coordinator first, then moderators in an order drawn from the knocker's peer). It does not go to the
group, so an ordinary member never sees who knocks and the group's record has no knock (this narrows R7).
Ordinary members see only that the call exists. The 16-seat screen and the reading of a knock are
unchanged below.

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
node and the challenge it asked for; it sends the join at once.

#### 9.4.8 Refusals are indistinguishable (AD20)

Nothing in the door answers "no". A `door_ask` that is not answered, a knock that is not acted on, an
`admit` that is never sent, a join that fails any step of §9.4.5, a join to a call that does not exist, to
a call without a door, to a room the sender is not in, to an ended call — every one of them produces **no
frame and no change of state visible to the sender**; the sender's call layer times out as it does for a
room that is not there. The knocker's screen has two outcomes: let in, or "nobody opened" after 30 s; an
opener who declines does nothing at all. Counters and logs of refusals keep no call id, no peer and no
node ID. The time a refusal takes, from step 1 to step 8, differs by the work of each step; an observer
who can time the coordinator learns how far a forged ticket got, and this is accepted (R12, Info).

#### 9.4.9 Media keys

A call with a door never seals its media with the invite's key (that key is in every link and
announcement the knocker may have seen); it draws a random key from its first seat and rotates it as
§9.3 says. The proof of the invite carries no authority for entry; the ticket does. **This is an exception
to §9.3, whose epoch 0 for an ordinary call is `HKDF(room secret)`:** the epoch 0 of a door call is a
**random secret drawn by the starter at the start of the call** and given to each seat over its end-to-end
session; the room secret takes no part in any key of a door call.

#### 9.4.10 Versions and old clients

- **Announcement.** `dv` absent: a call as before. `dv = 1`: a door of this section. A `dv` greater than
  the reader knows is read as an unknown door, which is a door: the reader offers no join without a
  ticket path and never takes the door for off.
- **Old client in a call with a door.** It ignores `dv`, `sl`, `kp`, `ch`, `tk`; it shows an ordinary call,
  **keeps its "Join" button**, and its join (with the invite's proof and no ticket) is refused by the
  coordinator in silence: after 30 s it sees that nobody opened, and it cannot see that a door was the
  reason. It never becomes coordinator (it announces no `door_v`). Nothing else of its calls changes.
- **`door_v` is a claim and gives no right.** `door_v` in a member's profile is its own claim, made by a
  seated member; it opens no door for it and puts nobody inside (§9.4.1). The election
  chooses only among the **seats of the newest signed manifest** (§9.4.6) and checks `door_v` against the
  join of that seat; a peer that is not seated and claims `door_v` is not a candidate.
- **Old coordinator.** A coordinator that does not know doors admits invite holders, so no door exists
  under it. A call with a door is therefore started only by a client that knows doors (the starter's own
  client is the first coordinator), and the election rule of §9.4.6 keeps every later coordinator door
  capable. For the pilot every node is on one build (decided 2026-11-15).
- **Ticket.** `ver` is 1; another value is refused. A later version adds a version, never changes a
  field of this one.
- **Messages.** New members are optional; new kinds are dropped by old readers.

#### 9.4.11 What is kept

In memory of the coordinator: seats, outstanding challenges (until used or 30 s), the grace records and
the removed journal. In memory of a node that may open: the queue of knocks. In the call record of every
member: the door flag, the salt and the starter. On disk: nothing. A restart ends the call for the node
(the room dies with the node), and with it every door.

#### 9.4.12 Not in 0.3.x

The mode in which any member may open the door; opening by a vote; a door that changes during a call; a
ticket that carries a name or a message; recalling a ticket; and a `deny` that tells a knocker no. None of
them has a field here.

#### 9.4.13 The 0.3.x v1 call layer (`internal/services/call`)

The 0.3.x product runs the v1 call layer, whose join is a JSON object and whose tree manifest is a signed
message flooded as `ActionTreeManifest`. The door is carried there as follows; the contract is the same
as in §9.4.5–9.4.6, and a node that cannot do any part of it **neither relays nor coordinates a door call**.

- **Join.** The join payload gains the optional members `door_v` (number) and `ticket` (hex of the ticket).
  The signals `door_ask` and `door_challenge` are two new call-layer actions with the members of §9.4.5.
  A v1 node that does not know them drops them like any unknown action.
- **Manifest.** The v1 manifest is JSON that is re-signed after re-serialisation, so the door's part is
  **one opaque member** `door_blob`: the base64url (no padding) of the bytes of the door manifest of
  `vectors/door.json` (`"EFDM" ‖ …`, §9.4.6's fields as bytes) followed by the 64-byte signature of the
  coordinator's device key over `"echofog/call2/door-manifest" ‖ bytes`. The JSON layer never parses or
  rewrites it; the v1 signature over the JSON covers it as a string; the door's own signature covers the
  fields. The vector `v1_door_blob` gives the exact string. A node that does not preserve `door_blob`
  through its re-serialisation must not relay a door call's manifest; a manifest whose `door_blob` the
  receiver cannot verify is ignored.
- **Hook from the app layer.** The coordinator does not know groups. The app layer gives it two hooks,
  as it gives `SetJoinGate`: `SetDoorChallengeGate(call, peer, node) bool` (is this node a member that may
  speak in the room; with **no copy of the log** it answers "unknown", and the rule of §9.4.5 applies) and `SetDoorTicketGate(call, peer, node, ticket) bool` (steps 6–8 of §9.4.5, read
  at call time), and a watch on the group log that tells the call layer a seat's person has left the
  group. A coordinator without the hooks refuses every ticket.
- **Cost.** The v1 manifest grows by at most 64 seats × 40 bytes plus the journals; it stays within the
  frame the flood already carries (to be confirmed in the code task).

**After a removal.** A group has no shared content key: the log travels in the end-to-end messages of
each pair, so a removed account reads nothing that was not sent to it. Members send it nothing new, and a
banned account is not even asked for what it pushes (the question names what the asker holds). It keeps the
invite of a call of the group, so the coordinator of such a call without a door reads the group at every
join (a refusal like any other) and again whenever the group changes, and takes out whoever is no longer a
member or may no longer speak in the room; the media key rotates as on a kick. A device whose account is
not known is refused. A coordinator that is out of the group by a member's log is not heard by that member:
nothing it signs is taken, it claims no lead, and the member elects a successor among those who are in,
without waiting for silence. A coordinator that takes the call over reads the group at once. Nothing on
the wire changes.

## 10. Conversation log: removals and copies

The events of a conversation log are signed by their authors and travel in chat/2 and in log sync;
every copy applies the same rules to the same set of events, whatever order they came in.

**Bodyless copies.** The signature covers the hash of the body, so anybody who holds an event can
cut the body off without breaking it. Only a message, an edit and a reach record may be stored or
passed on that way (a deleted message and its edits; a reach record a newer one replaced). A copy
without a body of any other kind, unknown kinds included, MUST NOT be stored, accepted or refused:
it takes no place under its author's number, and sync goes on asking for the event. A copy such as
this that an earlier build stored is dropped, and its number is asked for again.

**The full copy of a stored bodyless one.** When the full copy of a message or an edit comes after its
bodyless copy, and the message is not deleted, it takes the stored one's place and is weighed exactly
as if it had come first: rights to post, to comment, to attach files, to post links and to name
everybody, the channel, timeouts and cut-offs. A bodyless edit of a message that is not deleted
changes nothing: it neither empties nor replaces the text.

**When a copy erases a body.** The author's own deletion erases the body at once. Another's deletion
(a moderator's) hides the message at once, and a copy that holds the body erases it 7 days after the
date of the deletion (`ts_ms`; one dated ahead counts from when the copy took it) and never sooner
than 24 hours after the copy took it, if the deletion still counts then. While a message is deleted a copy MUST hand its events on without the body (sync,
passing on, history for a newcomer, a group file), also while it still holds it. A removal that
arrives later and takes the deleter's right away (after a split of the network) shows the message
again where the body is held, and it is handed on in full again.

**The start.** A group's membership history starts at one event, and the group's id names it. The
**start commitment** is SHA-256("echofog-group-start-v1" ‖ author key ‖ `seq` ‖ `lamport` ‖ `ts_ms` ‖
`kind` ‖ SHA-256(body)), numbers big-endian (`seq`, `lamport`, `ts_ms` in 8 bytes, `kind` in 4). It
leaves out `conv`, which the id decides. The genesis record carries it (`start`), and the id is
"fog_grp2_" followed by the hex of the first 16 bytes of SHA-256("echofog-group-id-v2" ‖ creator key ‖
`salt` ‖ `start`). A genesis whose id does not follow from these is refused, so nobody, the creator
included, can give a group another start under its id. The start is a roster by the creator with
`seq` 1, `lamport` 1 and an empty `prev`; `ts_ms` is the genesis's creation time. **Only a roster whose
commitment is the group's `start` counts**; every other roster is refused wherever its clock or id
places it. A group has this form from its creation; a group without `start` takes the creator's first
roster in log order that no cut-off takes away. The start is not cut off.

**The chain.** Every event carries `prev` (field 13), in the signed part and outside the body, so a
bodyless copy keeps it: the **full hash** of the event its author signed before it in this
conversation, empty for the first. The full hash is the 32 bytes of SHA-256("echofog-ev-v1" ‖ signed
bytes ‖ signature); the event's id is its first 16. A non-empty `prev` is appended to the signed bytes
after `ext`, length-prefixed like the other byte fields; an empty one adds nothing; any other length
than 0 or 32 is refused. The **first event an author signs after being let in** by a join somebody else
wrote carries the hash of that join instead (after a join of their own, their previous event is the
join itself). An author with an existing chain does the same, and one who comes back without it starts
there. A copy that has written an event since it was made goes on with its own chain: older events of
the same author that come back from the others afterwards do not become its head. `prev` costs 34 bytes
on every event. `seq` still orders an author's events for sync and shows
gaps.

**Forks.** Two events of one author with one `prev`, or two events under one number, are marked, and a
node writes the first kind to its journal. While nothing cuts the author, both count.

**What a removal saw.** A removal, a ban and a role change carry `MemberBody.seen`: the **heads of the
target's chains** the actor holds as full hashes (events of the target no held event of theirs names as `prev`), at
most 64 (one for each lane, §10.1), the highest numbers first when there are more. An empty `seen` means the actor held nothing
of the target. A body with more than 64 is refused. (`upto_seq` is no longer used by removals and
bans; a timeout still uses it.)

**The causal past** of `seen` is every event reached from its hashes by following `prev` through events of
the target. Where a link is not held, what lies behind it is not known to be in the past until the
event arrives; the conversation is then computed again. Nothing else waits for a missing link: events
of a member nobody cuts apply as they come.

**Cut-offs (removal and ban).** After a removal or a ban, an event of its target counts only if it is in
the causal past of `seen`. A leaving is a cut whose `seen` also holds the leaving itself. A member let
in again is cut no further for a **new chain**: an event whose chain reaches the hash of an allowed join
of theirs that comes after the cut, and that stands after that join in the log's order. This holds for
every kind, membership events and role definitions included. The member's own join is not cut off:
whether they may come back is decided by the ban and the invitation they meet. Where one cut takes
away another, the cut made by the higher rank is applied first.

**Demotion.** A role change that takes rights away (a permission lost, or a lower rank) carries `seen`
too: an event of the target that is not their own content (anything but a message, an edit or a
reaction), is not in the causal past of `seen` and stands before the change in the log's order does
not count. It cannot be placed back where the lost right was still held.

**A role definition that takes rights** (a permission, or rank, which takes those that go by rank) from a
role is a demotion of each of its holders that takes only the events that need a taken right: such an event
of a holder that stands before the definition and is not in the causal past of `seen` does not count. Its
`seen` holds 32 zero bytes and then, for each holder who used a taken right, the full hash of the last such
event in each of their lanes, at most 256 in all; a holder beyond that loses what the definer had seen too. A definition with an
empty `seen` (an older build's) or one that only adds cuts nothing.

**Operations ahead of their message.** A deletion, an edit, a pin, a reaction, a vote, the closing of a
poll or a thread name whose message is not held has no effect yet (a thread name in a direct chat too); when
the message comes, the operations that waited for it are applied, each weighed with the rights of the
message's channel, without computing the conversation again. It waits as long as it is stored. A copy keeps at most 1000 waiting operations of one
author in a conversation; one past that is not stored and is asked for again.

**A moderator's deletion** hides the message at once and the hidden body is handed to nobody. It stays stored for
seven days from the date of the deletion, and no less than a day from when the copy took it, and is then erased; if
the deletion is cut off before that (the deleter's removal, ban or demotion), the message is shown again. An
author's own deletion erases at once.

**Unban and revocation.** A ban is lifted only by a rank no lower than that of who banned; an invitation is
revoked by its maker, or by who manages roles with a rank no lower than the maker's.

**Limits.** An actor who holds only part of the target's history cuts the rest: `seen` says what they
saw. The same holds for a removal by somebody who holds nothing of the target (everything of theirs
falls, on every copy) and for a leaving signed by a device that lost its older chains. While a copy lacks
a link, it does not count what lies behind it, so copies agree once they hold the same events.
A member with more than 64 chains (lanes, and times let in again) has more than `seen` holds, and a later removal
keeps the newest 64. Events signed
by a build without `prev` are in no chain: after a cut of their author they do not count.

**Ownership does not move.** In a group with a start, an event that gives the role `owner` (a role
change, a join with that role) is refused. **Handing a group over is put off until epochs with
witnesses:** the owner signs the hand-over alone, and an owner who contradicts themselves, signing two
hand-overs on two branches of their chain, cannot be settled without somebody else's word on which
came first. The clock and the id are the signer's to choose, and freezing the group instead would give
a former key holder a button that freezes it. So the owner is the creator, and cannot leave while
others are in; they can close the group. Raising to admin and demoting stay. A node marks a fork of
any author's chain; one of the owner's is shown as a warning, and nothing is frozen.

**The fingerprint.** Two events can fill one number, so numbers alone do not tell what a copy holds.
Per author a copy has **tips**: the full hashes of that author's events it holds that no held event
names as `prev` (the heads, every branch of a fork included), and the `prev` values its events name
whose event it does not hold (the gaps). The two together decide the set of events held. The author's
**state** is SHA-256 over its heads in ascending order, then a zero byte, then its gaps in ascending
order, first 16 bytes. The conversation's fingerprint (`HelloItem.digest`) is the first 16 bytes of
SHA-256 over, for each author with an event held, in ascending order of the author's peer id: the id,
the highest number held with no gap below it (8 bytes), the state. `Want` carries for each such
author `seq`, `state` (field 3) and the gaps (`missing`, field 4, at most 32). Whoever answers sends,
besides the events numbered above `seq`: for an author whose state differs from its own, the events
at its own heads; and every event asked for in `missing` that it holds. A heads or a missing event may
name another the asker lacks; it is asked for in the next `Want`, which follows a page that changed
the fingerprint while a gap is left.

**Not covered by these rules.** A build that does not keep to them still takes such events, so copies of
old and new builds can differ until the old ones are updated. A kind a build does not know is refused
without its body: a later kind that is to travel stripped needs a build that knows it.

### 10.1 Device lanes

The devices of one account sign with one account key. So that two of them can write at once, an
event may carry `lane` (field 14): one byte, the number 1..63 that the account's device list gives
the writing device (objects.md §6). It is signed: a non-empty `lane` is appended to the signed bytes
after `prev` as the ASCII bytes "lane" and then the lane, length-prefixed; an empty one adds nothing.
An event whose `lane` is of another length or outside the range is refused, so an author has at most
63 lanes besides lane 0 on every copy, whatever order events come in. An event without it is in
**lane 0**.

**Which lane a device writes in.** The account's only device writes in lane 0. Once it has a number
it writes under it and never goes back to lane 0. A number the current list gives the device counts;
without one it goes on with the number it had, unless the list has given that to another device. A
device that is one of several and has no number does not write (a linked one from its first start),
nor does one the list does not hold.

**Per (author, lane):** `seq`, the chain `prev` continues, the numbers of the version vector, the
tips and the fingerprint, and what makes a fork (two events of one writer under one number or with
one `prev`). `Have` carries `lane` (field 5); the fingerprint of §10 goes over writers in ascending
order of the peer id in hex followed by the lane in hex. **Per author, whatever the lane:** who may
do what, the registers of edits, reactions and the like (equal clocks and authors: the higher lane
wins), `MemberBody.seen` (the heads over all the target's lanes), and the causal past, which follows
`prev` from one lane into another.

**The first event of a lane** names the author's newest event held (the highest clock), or the join
that let the author in where this lane has not named it yet. Two lanes may name one event: that is
not a fork.

**Closing and timeouts.** `CloseBody.last` has one entry per author and lane (`SeqEntry.lane`,
field 3), in ascending order of key then lane. A timeout says in `upto_seq` the last number seen in
lane 0 and in `MemberBody.upto_lanes` (field 11, `lane` and `seq`, at most 63) those of the other
lanes; a lane it does not name had nothing before it.

**Replaced votes, reactions and edits.** A copy drops the body only of an earlier one of the same
(author, lane) on the same subject, and takes a bodyless one at its word only when a later one of that
writer is held (for an edit, also the deletion of the message). What another lane of the author wrote,
whatever its number, replaces and confirms nothing.

**Older builds** do not know `lane`: the signature of such an event does not verify for them.

### 10.2 Removed devices in a group

**The device signature.** An event written in a lane also carries `device_sig` (field 16): the Ed25519
signature of the writing device's key over "echofog-ev-dev-v1" followed by the signed bytes without it.
The signed bytes of the account then end with "dev" and `device_sig`, length-prefixed. An event with
`device_sig` of another length, or without `lane`, is refused. An account that never had a second device
writes in lane 0 and carries neither.

**The record** is an event of kind 21 in a group: `DevicesBody` is `list` (1), the account's
`echofog/devices/2` object, and `seen` (2), the heads of the author's chains over all lanes, at most 64.
A copy takes it only if the list is signed by the event's author and `device_sig` verifies under the key
of the list's primary device, listed with the event's lane. Its author must be a member where it stands (one
of a banned or removed account has no effect); it needs no other right and no timeout stops it. Its list must be
one that may follow the list of the author's record before it (objects.md §6: the chain of the primary device, no
removed device listed again). Every takeover is stored, however close to another. A copy keeps
at most 32 records of one author in a conversation. It computes the conversation again for a record only when
the record changes what counts of the events held, and for at most 4 such records of one author an hour, takeovers aside (one
past that is not stored and is asked for again). The primary device writes one into every
group it is in when its list removes a device or was made by a takeover, and again when the list of a
group that holds a record changes (a device linked afterwards counts only once a record names it).

**The rule.** From the first record of an account in a group on, an event of that account in it,
membership events included, counts only if
- `device_sig` verifies under a key that a record lists for the event's lane and that no record removes; or
- it is in the causal past (§10) of `seen` of every record that removes its signer (of every record that
  the account, when the event has no signature that verifies). A device signature is therefore required
  even when one device is left: a device that has been one of several keeps its lane and goes on signing.

So what a removed device signed before its removal stays, what it signs afterwards has no effect, and the
order of arrival does not matter: a record that comes late takes the effects back. The start of a group
that its id names is never taken away. The records themselves are not cut. In direct chats there are no
records: a removed device is refused by the transport and by the sealing of letters.

**A takeover** (`reset_seq` above zero in the list) is shown by every copy as a system message of the
group, once for each `reset_seq`, at most one of a member within 24 hours (by the dates of the records) and at
most 3 of one member in all (the member chooses both), so
that the others see that the member's devices changed.

**Threat model.** The rule protects against a lost or stolen device that runs the ordinary application.
A removed device keeps the account key: a modified client can make its own device lists and records, or
take the account over, and is **not** stopped by this. Against it the other administrators ban the account
or take its role (the removal then cuts what they had not seen, §10); the owner of a group has no such
protection.

## 11. Conversation sync (`conv_sync`)

`PersonalMessageProto.conv_sync` (field 10) carries one `Sync` message: `hello`, `want`, `events`
(§10, "The fingerprint"), `ihave`, or `card_ask` / `card_answer` (§11.3). It travels inside the chat/2 plaintext (§4.3), so it is sealed to
the one member it goes to, like an event. A node answers only a participant of the conversation named
and says nothing to anybody else.

### 11.1 IHAVE: an event is announced to those who were not sent it

A group of more than 50 members does not get every event in full: its author sends it to 8 members
chosen at random, and the others learn of it from an **announcement**. In a smaller group the author
sends the event itself to every member, and nothing is announced.

`IHave` is `conv` (1), `event` (3): the full hash of one event (32 bytes, §10), and `heads` (4): the
heads of that event's author as the announcer holds them, at most 8 full hashes. Field 2 (`have`,
numbers per author) keeps its older meaning; a node of this version sends `event`.

- **Who announces, and what.** Only an event just written or just taken: never one that came by
  `events`, and never one whose own time is more than 5 minutes from the announcer's clock.
  **The author** announces to the members who are online and were not sent the event. **A first
  receiver**, a member that took the event as new from a session with its author, announces it once to
  the members who are online, except the author and whoever it passes the event on to in full. In a
  group of more than 50 members either of them tells at most 24 of those, chosen at random: the
  others hear of it from those who took it, so what one node sends does not grow with the group.
  **Nobody else announces: an `IHave` is never forwarded**, and an event fetched because of one is not
  announced again. *Online* means a session with that member is up now: no session is opened, and
  nothing is put in a mailbox, for an announcement. Others learn of the event by sync.
- **Receiving.** An `IHave` without `conv`, or with neither `event` nor `have`, is refused, and so is
  one with more than 8 heads or a hash that is not 32 bytes. A node that holds `event` and every head
  does nothing. Otherwise it waits 300 ms (`AnnounceWait`), since the event may be on its way in full, and if it still
  lacks one of them sends a `Want` (§10) to the announcer. It sends at most one such `Want` per
  conversation per second; an announcement that comes meanwhile is answered by the next one, to
  whoever announced last.
- **Limits.** A node sends at most one `IHave` per member and conversation per second; of the events
  of that second it announces the newest, and the `Want` that follows brings the rest by their numbers
  and chains. A node takes at most one `IHave` per second from one member, with a burst of 5, and
  drops the rest without an answer. What is dropped comes by sync.
- A build that does not know fields 3 and 4 sees an `IHave` without numbers and does nothing.

### 11.2 The check of an active group

While a group is **active** (the node wrote or took an event of it in the last 10 minutes) **and the
application's window is open**, the node compares that group with one of its online members chosen at
random every 30 seconds, plus or minus 5. In a group of more than 100 members the period is longer
in proportion (twice at 101 to 200, and so on), at most ten times: the request of a comparison names
every author, and its size grows with the group. This is at most once for a conversation, however many are
shown. The window says when it is open (on a change of visibility and on focus); until it has said so
it counts as closed, and while it is closed the timer stands still. At each check the node sends its
fingerprint (`hello`) and a `want`. Each side asks for what it lacks; two equal copies answer with nothing. This is a safeguard for what announcements and pushes
missed, not the way events travel. A node in the background, or with no online member, does not do
it.

**What this shows.** An announcement tells a member that the announcer holds an event, which the event
itself would have told. The check tells one member at a time that the node is online and has the group
open; it goes only over a session that is already up. No presence is published to anybody else.

### 11.3 Asking the neighbours for the card of an anchor

A record of a member (§4.2.1) may name its anchor by node ID and handshake key without the card, and
the sender of a letter may hold none. The sender looks in its card book, in the records of the other
members of the space that name the same node ID and key, and in the DHT. While the letter waits it
also asks neighbours.

`Sync.card_ask` (5) is `CardAsk{conv (1): the space, 16 bytes; node (2): the anchor's node ID; hs (3):
its handshake key}`. `Sync.card_answer` (6) is `CardAnswer{conv (1); node (2); hs (3); card (4): the
card envelope as its owner signed it, at most 1536 bytes}`.

- **Asking.** Only members of the space with whom a session is up, at most 3 at a time, never the
  member the letter is for, and at most one question per anchor in 60 s. The 3 are chosen at random
  among those not yet asked about this anchor; once all were asked, the turn starts again. No session is opened and
  nothing is put in a mailbox for a question; neither message is carried by a letter to a member.
- **Answering.** Only to a participant of the space, only about an anchor (node ID and key) that some
  record of that space names, and only with the public card of a server that keeps mail which the node
  holds. In every other case nothing is sent: having none is silence, not "no". A node takes at most
  10 questions a minute from one peer and drops the rest.
- **Taking an answer.** Only from a peer asked about that anchor in the last 2 minutes, once. The
  card is verified like any card: signature, term, node ID and handshake key as asked, a server that
  keeps mail. A card that fails is dropped and the letter goes on waiting; a card that holds is kept
  and the waiting letters are sent.
- A build that does not know fields 5 and 6 sees an empty `Sync` and does nothing.

**What this shows.** The question tells up to three members of the space that the sender is trying to
reach someone whose anchor it is. They already hold the records that name the anchor.

### 11.4 A log with many authors: ranges and buckets

A `Want` names every author the asker holds, some 56 bytes each. A log whose authors take more than
15 KiB of a `Want` (about 270) is **large** and is not asked for in one.

- Fields: `HelloItem.buckets` (3) and `reply` (4); `Want.from` (3) and `to` (4); `Events.from` (4)
  and `to` (5).
- **Ranges.** `from <= author < to` by the bytes of the author id; an empty bound is none. A `Want`
  with a range names, and is answered with, events of authors in it only; the pages of the answer
  carry the same range, and the rest (`More`) is asked for within it. A `Want` is cut so that each
  part is under 16 KiB, and the ranges of the parts together make the range asked.
- **Buckets.** An author belongs to bucket `first byte >> 2` (64 buckets). `buckets` is 64 digests of
  16 bytes in order: SHA-256 over the same fields as the digest of §10, for the authors of the bucket,
  cut to 16 bytes; a bucket with no author is zeros. A large log puts `buckets` into its `Hello`.
- **Unconfirmed tombstones** count as in a small log: the bucket of their author differs, and a ranged
  `Want` asks that author from below the oldest of them. The rest of a paged answer is asked for from
  what is held.
- **Asking.** To learn what it lacks, a node with a large log sends its `Hello` with `reply` set
  instead of a `Want`. The other side answers with its own `Hello` with `buckets` and without `reply`,
  and, since the digests differ, with `Want`s for the buckets that differ. The asker does the same
  with the buckets it got. A `Hello` sent in return never asks for another.
- A `Hello` without `buckets` that differs: a node with a small log answers with its whole `Want`; a
  node with a large one answers with its `Hello` with `reply` set.
- An empty page in answer to a request that came by mail (nothing new) is not sent for a ranged
  `Want`: the `Hello` before it has already answered.
- Version 2 is not released: no build of it without these fields is in use.
