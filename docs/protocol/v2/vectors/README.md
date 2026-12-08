# Test vectors

JSON test vectors for the deterministic constructions of protocol v2, written by the reference
generator in [gen/](gen/). Byte strings are lowercase hex. Times use the fixed clock
`1793664000` (2026-11-03T00:00:00Z).

## Reproducing

```
cd gen
GOWORK=off go run . -out ..
```

The generator uses only the Go standard library (Go 1.27: `crypto/ecdh`, `crypto/ed25519`,
`crypto/hkdf`, `crypto/mlkem`, `crypto/mlkem/mlkemtest`, `compress/flate`), `golang.org/x/crypto`
(ChaCha20-Poly1305, BLAKE2s, X25519) and `filippo.io/edwards25519` (field and point arithmetic for
Elligator2). Every input is `SHA-256("echofog v2 test vector seed: " ‖ name)`; each file lists the
seed names and values it used under `seeds`. Running it twice gives identical files, except the
DEFLATE bytes in `link.json`, which depend on the compressor (decoding is what is normative).

Before writing, the generator checks itself against external references where they exist: the RFC
8032 TEST 1 key and signature, the RFC 9000 Appendix A.1 varint examples, the RFC 9380 Appendix J.4.2
Elligator2 map, the order of the torsion point `T`, `forward(reverse(u)) = u` for every Elligator2
key, equality of X25519 results for dirty and clean keys, ML-KEM decapsulation of its own
encapsulation, and signature verification and canonical field order of every signed object.

## Files

| File | Contents | Spec |
|---|---|---|
| `varint.json` | QUIC varints, valid and non-minimal (to be rejected) | wire.md §6 |
| `frames.json` | every session-level frame type, mux frames, service frames (dht/2 and exit/2 with an access generation), datagrams, two whole-connection byte-stream mux sequences (several streams, PADDING, window, FIN, reset) | wire.md §5–§6, services.md §7 |
| `elligator2.json` | dirty ephemeral keys, representatives, forward map, a key without a representative, RFC 9380 cross-check, ECDH check | wire.md §2.2 |
| `noise3.json` | masking key, ephemeral, ECDH-keyed selector, Init keys and data keys (with a responder nonce), a 1300-byte Init datagram, data packets with packet-number protection, the responder's first answer (including recovery after 4998 lost packets) | wire.md §2.3–§2.6 |
| `reality2.json` | REALITY v2 token for a synthetic ClientHello, bound to the dialed address; C from a hybrid share | wire.md §3.2 |
| `signed-object.json` | envelope with the RFC 8032 key: a co-signed (2 of n) release manifest and an empty-body object | objects.md §1–§2, §9 |
| `node-card.json` | account key, device key and the account-signed device list; one server's public, peer and invitation cards signed by the device key (noise3 only outside the public card) | objects.md §3–§4, §10.3 |
| `link.json` | contact link (public card), an exit link with its access generation, and invitation link (invite card and secret), web forms | objects.md §10 |
| `handshake-transcript.json` | **normative** XKhfs, XKhfs with a live access proof (hidden node), XXhfs (throwaway identity with its own `hs` key) and XKhfs under `prev_hs` transcripts, a §8.4 sealed-record example each: every message, every step's `h`/`ck`/`k`/`n`, final keys; application-valid payloads and cards | handshake.md §12 |
| `handshake.json` | Noise initial `h`/`ck` for both suites, prologues with and without a bound responder ID, pre-message hash, payload encodings with GREASE, access proof, puzzle with HS_RETRY; inputs for the deferred transcripts | handshake.md |
| `kdf.json` | session secret, `sid`, path binding, a sealed record, relay circuit binding and rendezvous ID, a full chat/2 sealed envelope, a sealed mailbox/2 forward and public-queue proof of work, call/2 keys, two media units and their CALL_AUTH batch authenticator, the chat/2 PQXDH session key under `echofog/chat2/pqxdh`, day-keyed DHT keys for a card and a device list | handshake.md §9, wire.md §8, services.md, dht.md |
| `negative.json` | inputs that MUST be rejected: non-canonical bodies, `S ≥ L`, a small-order signer, out-of-window and wrong-address first packets | objects.md §2, wire.md §2–§3 |
| `convlog.json` | conversation-log events: a MSG with an attachment (body field 6) and its signed bytes, a group.close (kind 10) with no CloseBody entries, a group.close with CloseBody (last seq per author), a negative event whose attachment is not covered by the signature; checked against the code by `internal/services/convlog` (`convlog_vectors_test.go`) | conversation-log.md §2.2, §2.5 |
| `door.json` | the door of a voice room: bound call ids (form `d1.`, the same inputs under another starter, the lp8 boundary pair `ab`/`c` vs `a`/`bc`); 30 door tickets (two of them for a coordinator that holds no group log) with the context the coordinator verifies them in (outstanding challenges with their age on the coordinator's clock, group members and moderators): the starter's and a moderator's, a challenge 0, 30 and 31 s old, no challenge, another peer's challenge, a used one, another device or account, another call, group or room, a signer who is no one, the knocker's own signature, a moderator no longer listed, a starter who left the group, a knocker who is no longer a member, a signature over another challenge, a flipped signature bit, a key of another type, an unknown version, truncated, a trailing byte, too long; the door manifest (seats, removed journal, grace) with its signature and a flipped-bit case; two **sequences** (the challenge is one-shot; a join that fails after the look-up still takes it), the v1 `door_blob` string, and the four announcements `call`, `alive`, `knock`, `admit` with the size of the largest `admit`. Checked by the reference verifier in the generator. **The signature domain strings are constants of the generator and of the specification; the generator reuses one constant for signing and checking, so a typo in a domain is caught only by the implementation's test.** | services.md §9.4 |
| `dice.json` | fair dice and coin of a call: a roll of three for each of the seven sides (commitments, manifest, seed `R`, `uniform`, value), one seed read for every `N`, a manifest of 16 participants, the retry of the rejection loop **on given 64-bit draws** (a hash that reaches `x >= lim` has a chance below 2^-59, so no seed can be found; the draws fix the loop, and every roll above stops at counter 0), `expand`, and a negative set (a secret that does not open its commitment, a commit of another group, room, call or number of sides, a manifest with another commitment, `close` lists unsorted, repeated, of one, empty, of 17); checked by `internal/v2/call/dice` (`vectors_test.go`) | dice.md §3, §10 |
| `stage.json` | the roster of a stage: the `e` member of a `stage` message, the canonical roster bytes (epoch u32 BE, mode, the speakers' 32-byte peers sorted) and the roster hash `sr` (first 8 bytes of SHA-256, base64url), for an open roster, a stage with no speaker, two speakers given unsorted, and sixteen speakers at the top epoch; written and checked by `internal/v2/call/stage` (`vector_test.go`, with a copy in testdata) | stage.md §4.3, §3.5 |
| `names.json` | user names: a name claim, the record of it signed with a names key, and the puzzle solutions of a claim (12 bits) and a lookup (14 bits); written and checked by `internal/v2/names` (`vectors_test.go`), not by the generator | names.md §3, §4, §7 |

## Transcripts

`handshake-transcript.json` is produced by the generator's own Noise implementation (`gen/noise.go`).
It reproduced byte for byte the first transcripts of the two independent step-2 implementations, and
the clean-room implementation matches the application-valid transcripts on every step. The file has
four transcripts (XKhfs, XKhfs with a live access proof, XXhfs with a throwaway identity, and XKhfs
under a rotated `hs` key) plus a `rotation` block with the responder's failed first pass. To check
another implementation's output: `GOWORK=off go run . -crosscheck <its handshake-transcript.json>`
recomputes every transcript from that file's inputs and compares every initialisation step, every
message's bytes and steps (`h`, `ck`, `k`, `n`), and the final `h`, `ck`, `k_i2r`, `k_r2i`,
`session_secret` and `sid`, as Decision D15 requires.
