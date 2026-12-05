# Local fork of apernet/quic-go

This is `github.com/apernet/quic-go` at
`v0.63.1-0.20261004180939-a10df75c260c`, the version EchoFog already depended on,
with five numbered patches (§1–§4, §6) and two earlier local changes that predate the
numbering (§5). `go.mod` in `echofog-core-oss` points at this copy with a `replace`
directive. Test files (`*_test.go`), mocks, and the `integrationtests/`, `interop/`,
`example/`, `testutils/` and `metrics/` trees were dropped to keep the copy reviewable;
nothing in the library's own build path imported them. The exceptions are the fuzz
target for patch 3 and the tests of patch 4; see below.

To review, diff this tree against the upstream module at that version
(`go mod download github.com/apernet/quic-go@v0.63.1-0.20261004180939-a10df75c260c`
gives the cache path). Nine files differ in total: §1–§4 explain seven of them, §5 the
other two (`chrome_parrot.go`, `datagram_queue.go`).

## 1. No GREASE in the Chrome QUIC ClientHello
`internal/handshake/chrome_client_hello.go`

The `chromeQUICClientHelloSpec` used to add GREASE in five places (a GREASE cipher
suite, two GREASE-typed extensions bracketing the list, a GREASE curve, a GREASE
version and a GREASE key share) on the premise that real Chrome greases over QUIC.
Live captures refute that premise: Chrome 156.0.8078.81 (2026-11-06) and
157.0.8103.51 (2026-11-12, three connections each) carry no GREASE cipher,
extension, curve, version or key share in the QUIC Initial. Chrome greases its
*TCP* hello, not this one. SURV-5b therefore removed all five additions; the hello
now matches the captured reference in every field the fingerprint comparison
checks. `internal/v2/carrier/reality2/chromefp` gates that with a test that does
not consult the accepted-divergence list.

Two things stay as they were. The ECH extension is still `BoringGREASEECH()` when
no config comes from DNS: Chrome sends a GREASE-format ECH too. And the QUIC
transport parameters still include one greased parameter id
(`internal/wire/transport_parameters_chrome.go`): the captured Chrome Initial
carries one as well.

uTLS still reads its GREASE seed (2 × `ssl_grease_last_index` bytes) from
`tls.Config.Rand` even when the spec holds no `GREASE_PLACEHOLDER`, so the
randomness stream of patch 4's two-pass build is unchanged by this patch: the
pre-pass and the live handshake replay the same bytes.

## 2. Expose the TLS exporter from the uTLS (ChromeParrot) handshake
`internal/handshake/tls_conn_utls.go`, `internal/handshake/crypto_setup.go`,
`internal/handshake/interface.go`, `connection.go`

`utlsQUICConn.ConnectionState()` rebuilds a `crypto/tls.ConnectionState` field by
field. Its exporter (`ekm`) is an unexported func that cannot be carried across
from uTLS, so `ConnectionState().TLS.ExportKeyingMaterial` panics on a nil `ekm`.
That breaks EchoFog's peer-auth channel binding, which needs the TLS exporter.

uTLS's own `ConnectionState` keeps a working exporter (the handshake is TLS 1.3
and the config leaves `Renegotiation` at `RenegotiateNever`). Added a path that
reaches it:

- `utlsQUICConn.ExportKeyingMaterial` → the uTLS conn's exporter;
- `cryptoSetup.ExportKeyingMaterial` → the uTLS one for the parrot, else the
  crypto/tls `ConnectionState` exporter (which already carries `ekm`);
- the method on the `CryptoSetup` and `cryptoStreamHandler` interfaces;
- `Conn.ExportKeyingMaterial`, the public entry EchoFog's `quicMuxConn`
  calls instead of `ConnectionState().TLS.ExportKeyingMaterial`.

No existing behaviour changes: the stdlib (non-parrot) path returns exactly what
`ConnectionState().TLS.ExportKeyingMaterial` did.

## 3. The negotiated TLS group on the uTLS path, and the QUIC payload ceiling
`internal/handshake/tls_conn_utls.go`, `internal/handshake/server_hello_group.go`,
`interface.go`, `config.go`, `connection.go`

EchoFog decides sealed mode from the negotiated TLS group (`docs/protocol/v2/wire.md`
§8.5): `X25519MLKEM768` is never sealed, a classical group is. On the stdlib path
`crypto/tls` fills `ConnectionState.CurveID`. The ChromeParrot adapter rebuilt
`ConnectionState` field by field and left `CurveID` at zero, although uTLS knows
the group (it keeps it in the unexported `testingOnlyCurveID`). A uTLS client
therefore saw a classical group where a `crypto/tls` server saw
`X25519MLKEM768`: the two sides disagreed about sealing and the path could not
carry a stream.

The adapter now reads the group from the ServerHello it is already handed. The
Initial-level handshake bytes are buffered across CRYPTO frames until one complete
handshake message is available; `serverHelloKeyShareGroup` parses the
`key_share` entry of a ServerHello and skips a HelloRetryRequest (both are
`server_hello`, distinguished by the fixed HelloRetryRequest random), so the
second ServerHello decides. `ConnectionState()` then sets
`CurveID: tls.CurveID(c.curveID)`. A group that cannot be read stays zero, which
EchoFog treats as classical (sealed), never as post-quantum.

The same patch makes the advertised `max_udp_payload_size` configurable. It usedto be hardcoded to 1452 in the transport parameters of both client and server.
`wire.md` §5.1 requires the noise3 value to be reduced by the L0 packet overhead
and the shape profile's maximum padding, because the inner QUIC datagram must
still fit one outer datagram. `quic.Config` gained `MaxUDPPayloadSize` (uint16;
0 keeps the old 1452; below 1200 is rejected). Path MTU discovery already treats
the peer's advertised value as its ceiling, so both ends of a noise3 path settle
on the reduced size. `ChromeParrot` still overwrites the parameter with Chrome's
1472, since there the value is part of the fingerprint.

`internal/handshake/server_hello_group_test.go` is the only test file in this
copy: a fuzz target for the parser above (30 s clean, 3.6M execs).

## 4. A hook for the EchoFog REALITY v2 token in `ClientHello.random`
`interface.go`, `config.go`, `connection.go`, `internal/handshake/crypto_setup.go`,
`internal/handshake/tls_conn_utls.go`, `internal/handshake/client_hello_hook.go`,
`internal/handshake/chrome_client_hello.go`

`quic.Config.ClientHelloHook` is called before a `ChromeParrot` client builds its
ClientHello. It receives two things and returns the 32 bytes to put in
`ClientHello.random`:

- `ch0` — the exact marshalled ClientHello handshake message (type byte, 3-byte
  length, body) with `random` zeroed. This is the value `wire.md` §3.2 hashes into
  the token's associated data.
- `c` — the private X25519 key of the hello's `X25519` key share (or of the
  `X25519MLKEM768` share's X25519 half when there is no separate `X25519` entry).
  The token key is derived from `X25519(c, mask_pub)`, so the client must know it.

The token cannot be computed in one pass: `random` is drawn before the key shares
exist, and the associated data covers the finished hello. Patch 4 therefore builds
the hello twice over one recorded randomness stream:

1. **Pre-pass.** A throwaway uTLS QUIC client builds the hello with `crypto/rand`
   (or the caller's `tls.Config.Rand`) behind a recording reader. The reader serves
   zeros for the first 32 bytes — the client random — and records everything else.
   The resulting `QUICWriteData` event at the Initial level is CH0.
2. **(T12.6) The fork picks the X25519 key itself.** uTLS generates key shares with
   `ecdh.GenerateKey(rand)`, which since Go 1.24 ignores `rand` unless
   `GODEBUG=cryptocustomrand=1`, so the key cannot be learned from the randomness stream. The
   fork instead creates one X25519 key (`NewPrivateKey` over 32 `crypto/rand` bytes) and one
   ML-KEM-768 key, writes their public halves into the X25519 and X25519MLKEM768 shares of the
   spec (uTLS keeps a share whose `Data` is already set; as in Chrome one X25519 key serves both
   shares), and after `ApplyPreset` installs the private keys in
   `UConn.HandshakeState.State13.KeyShareKeys`. `UQUICConn` hides its `*UConn`, so
   `uconnOf` (`internal/handshake/utls_uconn.go`) reaches it with `reflect` + `unsafe` and fails
   closed if the uTLS layout changes (test `TestUconnOf`). `checkShare` verifies the key against
   CH0's share before the hook runs.
3. The hook returns the token, and the real handshake replays the recorded stream
   with the token in place of the first 32 bytes. Every other byte of the hello is
   identical, so the server's `CH0` equals the one the hook saw.

Two parts of the hello that uTLS draws from `crypto/rand` rather than from
`tls.Config.Rand` are shared between the passes: the GREASE ECH extension (its
payload length and contents) and the `quic_transport_parameters` extension (its
greased transport parameter). The extension order, which Chrome permutes per
connection, is drawn once per connection from `crypto/rand` and applied to both
passes with the same seed.

**No toolchain requirement (since T12.6).** The hook no longer depends on `crypto/ecdh`
honouring `tls.Config.Rand`, so neither `GODEBUG=cryptocustomrand=1` nor `//go:debug` is needed
and the client works inside a gomobile library, which has no `main` package. The recording and
replay readers still serve the one-byte `MaybeReadByte` probe from a separate source in case the
setting is on for other reasons.

`client_hello_hook_test.go` checks the whole path: the hook's `CH0`, the private key
it receives against the hello's share, the random on the wire (decrypted from the
client's Initial packets) and a completed handshake. It runs without any GODEBUG.


## 4a. `InitialPacketSize` below Chrome's under ChromeParrot (T3.12)

`config.go`: ChromeParrot pins `initialPacketSize` to Chrome's 1250. A smaller explicit
`Config.InitialPacketSize` is now kept (never a larger one). The REALITY v2 client asks for 1232
towards an IPv6 address, so the Initial datagram (1232 + 48) fits a path of PMTU 1280.

## 4b. Small Initial datagrams for noise3 (N3-FIX)

`interface.go`, `config.go`, `connection.go`, `packet_packer.go`, `server.go`,
`internal/wire/transport_parameters.go`

noise3 must keep every datagram before the first answer at 1200 bytes or less, and the Init adds 71
bytes, so the inner Initial cannot be padded to RFC 9000's 1200. Two `quic.Config` fields:

- `AllowSmallInitial`: a server accepts Initial datagrams below 1200 bytes (`server.go`) and does not
  pad its own Initial packets (`packet_packer.go`); the anti-amplification limit still counts the bytes
  it received. The floors of `InitialPacketSize` and `MaxUDPPayloadSize` drop from 1200 to 800
  (`config.go`), and a peer's `max_udp_payload_size` parameter is accepted from 800
  (`transport_parameters.go`).
- `InitialFlightSize`: a client sends every datagram at this size until its handshake completes
  (`connection.go` `maxPacketSize`; the packer already pads client Initial datagrams to that size), then
  `InitialPacketSize` again. Valid from 200, only with `AllowSmallInitial`.

Both are off by default, so no other user of the fork changes behaviour. Both ends of a noise3 flow are
EchoFog, which is why the RFC 9000 §14.1 minimum can be waived there (wire.md §2.4).

## 6. Stream receive windows out of a budget (ANCHOR-WINDOW-2)

`interface.go`, `config.go`, `connection.go`

Upstream asks the application before it grows a connection window, but not a stream window. A relay
holds what the far ends of its circuits do not read, so it starts its streams small and lets the ones
that are read grow only while a process-wide budget lasts. Two `quic.Config` fields:

- `AllowStreamWindowIncrease`: called when auto-tuning wants to grow the receive window of a stream; a
  false answer keeps the window.
- `StreamCompleted`: called when a stream is done both ways and dropped, so the application returns
  what the stream grew by. Streams still open at a close are not reported; the application watches
  `Conn.Context`.

Both are off by default, and neither changes the wire format: only the offsets of MAX_STREAM_DATA
differ. Tests: `internal/v2/carrier/quicx/window_test.go` in the core module.

## 5. Earlier local changes (present before patches 1-4)

These two changes were already in EchoFog's copy when the numbered patches were
introduced. They are listed here so the fork is fully accounted for; a diff against
upstream shows them alongside §1-§4.

### 5.1 `chrome_parrot.go`: `ChromeParrotKeyShare`
Adds the exported `ChromeParrotKeyShare(rand io.Reader, alpn []string) ([]byte, error)`,
a thin wrapper over `internal/handshake.ChromeParrotKeyShare`. It builds a throwaway
Chrome ClientHello over the given randomness and returns its key_share extension body.
v1's REALITY QUIC dial (`internal/network/mimicry`, `internal/network/quic_reality_conn.go`)
uses it to predict the key share before sending the stealth token. v2 does not use it;
the change is inert for callers that do not call it.

### 5.2 `datagram_queue.go`: deeper queues and a drop counter
Raises `maxDatagramSendQueueLen` from 32 to 64 and `maxDatagramRcvQueueLen` from 128 to
2048, so a burst (a video keyframe is hundreds of datagrams) is not discarded while the
reader pauses. Adds `DiscardedDatagrams() uint64`, a process-wide counter of received
DATAGRAM frames dropped because the receive queue was full. No wire behaviour changes;
buffers are bounded, and the queues live only for a connection.

### 5.3 `internal/ackhandler/sent_packet_handler.go`: a path migration keeps an installed controller
`MigratedPath` replaced the congestion controller with Reno even when `SetCongestionControl` had
installed another one, so after a NAT rebinding a media connection fell back to the loss-driven floor
for the rest of its life. The installed controller is now kept (`customCongestion`), and the swap is
done under `congestionMutex`. Without an installed controller nothing changes. No wire behaviour changes.

### 5.4 `internal/ackhandler/sent_packet_handler.go`: adaptive reordering tolerance (STREAM-FIX-3)
The loss detector declares a packet lost when 3 packets or 9/8 RTT have passed. On a line with jitter
and no loss that reads every overtaken packet as lost, and `detectSpuriousLosses` computed the
reordering it saw (`maxPacketReordering`, `maxTimeReordering`) but never used it. Now a spurious loss
raises the packet threshold to `maxPacketReordering+1` (at most 128) and the minimum loss delay to
`1.125 x maxTimeReordering` (at most 300 ms); the lost-packet tracker holds 512 packets (was 64) and
its horizon is at least 600 ms. The raise decays: its excess over the default halves for every
`max(16 x SRTT, 500 ms)` without a spurious loss, so a burst of jitter does not slow the detection of
real losses for the rest of the connection. A peer can raise the tolerance only by acknowledging
packets late, and only up to the caps; the cost is a later retransmission of lost stream data (at
most 300 ms), and it decays. No wire behaviour changes. Unit tests: `internal/ackhandler/reorder_test.go`.
