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
with a task other than `SURV-3`, `SURV-5`, `SURV-5b` or `SURV-6` fails too. The `ws2` section uses
the same shape and must point at `SURV-3` or at `permanent` when the divergence is inherent to the
WebSocket carrier and the reason says why no task can close it; QUIC entries point at `SURV-5b`.

## QUIC GREASE: the written answer

**Chrome does not send GREASE in the QUIC Initial, and our profile no longer does either.** The
stored Chrome 156.0.8078.81 sample (2026-11-06) and a fresh capture of the installed Chrome
157.0.8103.51 (2026-11-12, three connections, all identical) both have no GREASE cipher suite, no
GREASE-typed extension, no GREASE curve, version or key share; `grease_first` and `grease_last`
are false and the JA4 is `q13d0312h3_55b375c5d22e_178839b6cec1`. Chrome's *TCP* hello, by
contrast, does grease (its GREASE cipher, group, version and two extensions are in
`chrome-156...-tcp.json`).

The quic-go fork's patch #1 used to add a GREASE cipher, two bracketing GREASE extensions, a
GREASE curve, version and key share on the premise that real Chrome greases over QUIC. The
captures refute that premise, and SURV-5b removed those five additions
(`third_party/quic-go/internal/handshake/chrome_client_hello.go`, `ECHOFOG-PATCH.md` §1). The hello
now matches the reference in every field `Compare` checks: ciphers, extension set, GREASE
positions, groups, versions, key shares and body lengths. `TestQUICInitialMatchesChromeReference`
gates this with no allow-list, so a GREASE value added back fails the test directly rather than
being excused by `known-divergences.json`.

Two things stay as they are, on purpose. ECH is still sent in its GREASE form when no config comes
from DNS: Chrome sends a GREASE-format ECH too, and `Compare` checks the outer shape only (payload
length is random per connection). The QUIC *transport parameters* still carry one greased parameter
id, because the captured Chrome Initial carries one as well (`id 2570` in the stored sample).

GREASE is not a protocol error either way — a peer must ignore it — but it is a fingerprint
difference, and a JA3/JA4 observer comparing with a real Chrome can see it.

## Current divergences (reference Chrome 157.0.8103.51, 2026-11-12)

Exact lines are in `internal/v2/carrier/reality2/chromefp/testdata/known-divergences.json`.

| Reference → profile | Divergence | Why | Closed by |
|---|---|---|---|
| Chrome 157 TCP → ws2 outer hello | `User-Agent` follows the hello: Chrome 133 | closed by SURV-3 |
| Chrome 157 TCP → ws2 outer hello | ALPN `http/1.1` only, Chrome offers `h2,http/1.1` | the upgrade runs over HTTP/1.1 and the WebSocket client cannot use RFC 8441 over h2; the list stays a subset of the reference | permanent |
| ws2 outer hello | ALPS agrees with ALPN (`http/1.1`) | both extensions are narrowed in one place, `ws2.outerHelloSpec` | closed by SURV-3 |

The eight QUIC Initial divergences SURV-1 recorded were all consequences of the fork's GREASE; SURV-5b
removed it, and the `quic` array in `known-divergences.json` is now empty. `TestQUICInitialMatchesChromeReference`
compares the QUIC hello with the stored reference without consulting that list, so a new QUIC difference
(including GREASE coming back) fails immediately.

The four TCP divergences (JA4, `0xca34`, the signature schemes, `body_lens`) were the Chrome 133 uTLS preset
lagging the browser. SURV-6a' replaced the preset: the TCP and ws2 hello is `chromehello.TCPSpec`, written out
field by field from the stored snapshot (`internal/v2/carrier/reality2/chromehello`), and the `tcp` array of
`known-divergences.json` is empty. `TestTCPHelloEqualsNewestSnapshot`, `TestDialerHelloIsTheNewestSnapshot`
and `TestWS2HelloIsTheSnapshotWithTheWebSocketALPN` compare with the newest snapshot without consulting the list;
when a newer snapshot is stored they fail until the hello is rewritten. The snapshot holds the parsed shape, not
raw bytes: the content of the 186-byte trust_anchors body is not in it, and a fixed list of the same structure
stands for it (see the package documentation).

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
   review. The run merges into the file instead of rewriting it: only the section of the transport
   that was captured (`tcp` or `quic`) is rebuilt, the other section and `ws2` keep their entries,
   and `chrome` is set to the installed version. A single-subtest run
   (`-run TestLiveChrome/tcp`) therefore refreshes only `tcp`; run the other transport as well before
   reviewing the diff.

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
