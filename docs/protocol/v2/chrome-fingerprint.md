# Keeping the ClientHello profile in step with Chrome (T2.6d, H6; SURV-1)

The `reality2-quic` and `reality2-tcp` clients imitate the current stable Chrome (wire.md §3.1, §4.1),
and `ws2` puts the same hello under its WebSocket upgrade. A profile one stable version behind is a
signature, so it is checked against a live Chrome. A profile more than one stable version behind
blocks the release (checked in T15.3).

## What is checked

`internal/v2/carrier/reality2/chromefp` parses a ClientHello into a secret-free `Sample` (JA4, ciphers,
extension set, GREASE places, groups, signature algorithms, key shares with sizes — the post-quantum
share included —, ALPN, ALPS, certificate compression, ECH shape, QUIC transport parameter ids and
small values) and `Compare` lists the differences. Chrome permutes the extension order per connection,
so the set is compared. The ECH payload length is random and ignored.

* `TestProfileMatchesStoredChromeSample` — CI: our TCP and QUIC profiles against the newest
  `testdata/chrome-<version>-<tcp|quic>.json`. No browser needed. It also checks that the
  `chrome` version in `known-divergences.json` is the version of the newest stored sample.
* `TestStoredSamplesAreSelfConsistent` — a stored sample must name the version, transport and source
  its file name says.
* `TestWS2HelloMatchesReference` (in `internal/v2/carrier/ws2`) — the two parts ws2 decides alone:
  the User-Agent against the hello profile it sends, its ALPN against the stored Chrome TCP hello,
  and ALPS against its own ALPN. The hello shape itself is covered by the test above.
* `TestLiveChrome` — runs the installed stable Chrome headless (fresh profile, `--host-resolver-rules`
  mapping only a `.test` name to loopback, everything else unresolvable) against a loopback TCP/UDP
  server that records the ClientHello and the QUIC Initial. It takes three captures per transport,
  requires them to agree, compares our profile with the live Chrome and, when the stored sample is of
  the same version, the live Chrome with that sample. A stored sample of another version (a CI runner
  lags or leads the machine that refreshed `testdata`) is logged as drift and skips only the
  stored-sample comparison: our profile is still checked against the Chrome that is installed.
  It skips with a reason when no Chrome is found (`CHROME_BIN` overrides the search). Nothing leaves
  the machine.
* `TestStaleProfileIsRed` — a Chrome 120 profile must not match the current sample.

`known-divergences.json` is not a blanket excuse. Every entry is an object:

```json
{"divergence": "<the exact line Compare prints>", "reason": "<why it is accepted>", "task": "SURV-3"}
```

A divergence outside the list fails; a listed one that is gone fails; an entry without a reason or
with a task other than `SURV-3`, `SURV-5` or `SURV-6` fails too. The `ws2` section uses the same
shape; its entries point at `SURV-3` or at `permanent` when the divergence is inherent to the
WebSocket carrier and the reason says why no task can close it.

## QUIC GREASE: the written answer

**In our captures Chrome does not send GREASE in the QUIC Initial.** The stored Chrome
156.0.8078.81 sample (2026-11-06) and a fresh capture of the installed Chrome 157.0.8103.51
(2026-11-12, three connections, all identical) both have no GREASE cipher suite, no GREASE-typed
extension, no GREASE curve, version or key share; `grease_first` and `grease_last` are false and
the JA4 is `q13d0312h3_55b375c5d22e_178839b6cec1`. Chrome's *TCP* hello, by contrast, does grease
(its GREASE cipher, group, version and two extensions are in `chrome-156...-tcp.json`).

Our `reality2-quic` profile is the quic-go fork with patch #1 (`ECHOFOG-PATCH.md`), which adds a
GREASE cipher, two bracketing GREASE extensions, a GREASE curve, version and key share to the QUIC
hello. `Compare` therefore lists eight differences (ciphers, extensions, `grease_first`,
`grease_last`, groups, versions, key shares, body lengths). The patch's premise — "real Chrome QUIC
sends GREASE" — is not supported by these captures. This is not a protocol error: a peer must ignore
GREASE. It is a fingerprint difference, and a JA3/JA4 observer that compares with a real Chrome can
see it. The state is recorded as an accepted divergence; **SURV-5 decides whether to remove GREASE
from the QUIC hello or to keep it** after a capture from another OS/network (SURV-9/SURV-10) shows
Chrome greasing there. Repeat the capture on the next stable Chrome before deciding.

ECH-GREASE is in a different position and is **not** a divergence: our GREASE ECH has the same
outer shape as Chrome's real ECH (outer type 0, KDF 1, AEAD 1); the payload is random per connection
and `Compare` ignores its length by design.

## Current divergences (reference Chrome 157.0.8103.51, 2026-11-12)

Exact lines are in `internal/v2/carrier/reality2/chromefp/testdata/known-divergences.json`.

| Reference → profile | Divergence | Why | Closed by |
|---|---|---|---|
| Chrome 157 TCP → `HelloChrome_Auto` (Chrome 133) | JA4 `t13d1517h2_…f10ceb9fcfd7` vs `t13d1516h2_…d8a2da3f94cd` | uTLS preset is 24 stable versions behind; missing extension and three signature schemes | SURV-5 |
| Chrome 157 TCP → profile | extension set has no `0xca34` (trust_anchors) | Chrome 157 sends trust anchor IDs; the 133 preset does not | SURV-5 |
| Chrome 157 TCP → profile | `sig_algs` has 8 classical schemes, Chrome has GREASE + ML-DSA (`0904/0905/0906`) + 8 | preset predates the post-quantum signature schemes | SURV-5 |
| Chrome 157 TCP → profile | `body_lens`: 13 is 18 vs 26, no `51764:186` | direct consequence of the two rows above | SURV-5 |
| Chrome 157 QUIC → ChromeParrot | ciphers/extensions/`grease_first`/`grease_last`/groups/versions/key shares/body lengths | the fork adds GREASE in five places; our captures show none in Chrome (section above) | SURV-5 |
| Chrome 157 TCP → ws2 outer hello | `User-Agent` follows the hello: Chrome 133 | closed by SURV-3 |
| Chrome 157 TCP → ws2 outer hello | ALPN `http/1.1` only, Chrome offers `h2,http/1.1` | the upgrade runs over HTTP/1.1 and the WebSocket client cannot use RFC 8441 over h2; the list stays a subset of the reference | permanent |
| ws2 outer hello | ALPS agrees with ALPN (`http/1.1`) | both extensions are narrowed in one place, `ws2.outerHelloSpec` | closed by SURV-3 |

The profile is more than one stable version behind, so the T15.3 release gate stays closed until
SURV-5 updates the preset.

## When a new stable Chrome comes out (about every 4 weeks) and before each EchoFog release

1. Refresh the reference from the installed stable Chrome. Nothing leaves the machine: the capture
   host is `chrome-sample.test`, resolved to loopback by Chrome's resolver rule.

   ```bash
   cd echofog-core-oss
   GOWORK=off CHROMEFP_UPDATE=1 go test ./internal/v2/carrier/reality2/chromefp -run TestLiveChrome -v
   ```

   This writes `internal/v2/carrier/reality2/chromefp/testdata/chrome-<version>-{tcp,quic}.json`
   (three connections per transport, required to agree). Keep the sample of the previous stable
   version, delete older ones.

2. Compare and record. The CI test prints every new divergence:

   ```bash
   GOWORK=off go test ./internal/v2/carrier/reality2/chromefp ./internal/v2/carrier/ws2 -count=1
   ```

   For each new line add an entry to the `tcp`, `quic` or `ws2` array of
   `testdata/known-divergences.json` with the exact `divergence` text, a `reason` and the fixing
   `task`. Set `chrome` to the new version — the test fails if it does not match the newest stored
   sample. `GOWORK=off CHROMEFP_ACCEPT=1 go test … -run TestLiveChrome` drafts the list from the
   live result: it keeps the reason and task of lines that were already there, adds new lines with
   both empty, and the test keeps failing until they are written. The git diff of the file is the
   review.

3. A divergence is a security-review item, not a quiet fix: decide the profile change (uTLS preset,
   fork patch `chrome_parrot.go` / `ECHOFOG-PATCH.md`), make it, and re-run both tests. Remove the
   entry when the divergence is gone — a listed divergence that no longer appears fails the test.

4. ws2 reads the same reference file (its ALPN comes from the newest `chrome-<version>-tcp.json`).
   The outer hello has no separate stored artifact of its own. Its User-Agent is derived from the
   version of the hello that is sent, and `ws2.outerHelloSpec` narrows ALPN and ALPS together; the
   ws2 test calls that function instead of repeating the narrowing (SURV-1, Н3).

## What is still missing

* **Firefox reference: needs a capture.** There is no Firefox sample in
  `internal/v2/carrier/reality2/chromefp/testdata` or in `testbed/browserprofiles/profiles.json`,
  and Firefox is not installed on the capture machine. The owner has to capture a stable Firefox
  ClientHello (TCP) against a loopback listener, the same way `TestLiveChrome` does for Chrome, and
  put the secret-free sample next to the Chrome ones. Until then Firefox is not part of the gate.
* **Chrome HTTP/1.1 / WebSocket reference: needs a capture.** The stored Chrome hello offers
  `h2,http/1.1`; there is no sample of a hello shaped for an HTTP/1.1 upgrade. The ws2 comparison
  therefore uses the general Chrome TCP hello. SURV-6 owns the h1 reference and the padding work.
* `testbed/browserprofiles/profiles.json` is the lab detector database, not this gate. Its Chrome
  entry was captured on 2026-11-05 with the version not reported and is not used as the reference.
