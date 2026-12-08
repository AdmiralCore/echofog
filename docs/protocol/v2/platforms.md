# Platforms: mobile builds and capability profiles

**Decision D41.** The v2 core MUST build with `gomobile bind` for Android first and iOS later, and a
phone MUST be a full v2 peer. Everything that differs between platforms is local policy, selected by a
runtime **profile** and explicit **capability flags** that the app passes at start. Nothing in this
document changes a byte on the wire.

This is not a protocol layer. It constrains implementations so that every platform speaks the
protocol of the other documents.

## 1. Core build

### 1.1 Targets and rules

- `gomobile bind -target=android/arm64,android/amd64` and `-target=ios/arm64` MUST succeed for the
  protocol core (everything below the app: L0–L7, services, storage). android/amd64 covers emulators.
- **No cgo in EchoFog's own code.** Cryptography, QUIC, the mux, the DHT and storage are pure Go, and
  no EchoFog package may `import "C"` (today none does; it must stay that way). iOS builds link through
  gomobile with the external linker the Go toolchain requires: Go uses external (cgo) linking for
  every `ios` target even when no package uses cgo, so `CGO_ENABLED=0` is not possible there. Android
  builds work with `CGO_ENABLED=0`.
- **Build tags with portable fallbacks.** Every platform-specific file sits behind a build tag, and
  every such file has a fallback that compiles everywhere else and keeps the protocol working, possibly
  slower. Note that `GOOS=android` also satisfies the `linux` tag and `GOOS=ios` satisfies `darwin`, so
  a file meant only for desktop Linux needs `linux && !android`.
- **No subprocesses.** The core MUST NOT run `os/exec` commands on mobile (the app sandbox forbids
  them).
- **No ambient environment.** The app passes the data directory, the profile, the flags and any file
  descriptors; the core reads no fixed paths, no current directory, no environment variables.
- **A thin binding package** (for example `mobile/`) exposes only types gomobile can bind (strings,
  numbers, byte slices, simple interfaces for callbacks). It is the only package the app imports.
- **Network discovery comes from the app.** On Android 11+ (`targetSdk ≥ 30`), apps cannot read
  netlink route information, so Go's `net.Interfaces()` and `net.InterfaceAddrs()` fail. The app
  passes local addresses and network changes (from `ConnectivityManager`/`LinkProperties`; on iOS from
  `NWPathMonitor`) through a callback; the core never relies on those two calls on mobile.
- **Own sockets must bypass the VPN.** When the app runs a `VpnService`, every socket the core opens for
  peers MUST be passed to the app's `protect(fd)` callback before use (otherwise the core's traffic
  loops into its own tunnel).

### 1.2 Pieces that are not portable today, and their fallbacks

Found in the current `dev` code (`echofog-core-oss` and `echofog-desktop-oss`):

| Piece | Where today | Problem on mobile | Fallback |
|---|---|---|---|
| UDP GSO send (`UDP_SEGMENT`) | `internal/network/dpi/gso_linux.go` (`//go:build linux`), used by `obfs_oob.go` | compiles on Android (linux tag) but kernels and SELinux policy vary; iOS has none | probe once at start; on failure, or with flag `udp=restricted`, one `WriteTo` per datagram. iOS: never compiled |
| Batched receive (`recvmmsg`) | `internal/network/dpi/mux_read_linux.go` (`ipv4.Message`, batch 16) | may be refused on some Android kernels | `dpi/mux_read_other.go` path: one `ReadFrom` per datagram, selected at run time after a failed batch read |
| ECN and other control messages | `internal/network/dpi/oob_unix.go` (`linux \|\| darwin \|\| freebsd`, `x/sys/unix`) | builds for android and ios; cmsg support differs | `oob_other.go`: no control messages; ECN not set (wire-neutral) |
| Windows socket options | `internal/network/bind_windows.go`, `exit_gateway/udp_transient_windows.go` | Windows only | already tag-separated; nothing needed |
| TUN with Wintun and WFP helper | `internal/network/tunmode/helper_windows.go`, `wintun_embed_*.go`, `wintun_*.bin` | Windows only | Android: TUN from the `VpnService` file descriptor handed to the core (§2, flag `tun_fd`); tun2socks engine fed by `fd://`. iOS: the `NEPacketTunnelProvider` packet flow through a callback |
| TUN on Linux via the `ip` and `resolvectl` commands | `internal/network/tunmode/helper_linux.go` (`exec.Command`), `helper.go` (`windows \|\| linux`) | the `linux` tag also selects it on Android, where subprocesses and root are unavailable | tag it `linux && !android`; Android uses `helper_other.go` plus the file-descriptor path |
| memguard locked pages | `internal/crypto/keymanager/*` (`memguard.NewEnclave`, 33 call sites) | `mlock` is limited (Android `RLIMIT_MEMLOCK` is often 64 KiB) or unavailable; failures must not stop the node | **best-effort mode**: try to lock; if locking fails, keep secrets in ordinary memory, still sealed with memguard's enclave encryption and wiped after use; report "memory protection reduced" to the app. Platform keystores (Android Keystore, iOS Keychain) protect the at-rest key instead |
| OS secret protection (DPAPI) | `internal/protection/osprotect/dpapi_windows.go`; `osprotect_other.go` returns none | no DPAPI | Android Keystore / iOS Keychain through an app callback that wraps and unwraps the storage key |
| UPnP, NAT-PMP, PCP | `internal/network/portmap/gateway/{upnp,natpmp,pcp}.go`, gateway discovery via `go-netroute` and `net.Interfaces()` | netlink route access is blocked on Android 11+; mobile networks are CGNAT, so mapping rarely works and costs battery | off on mobile (flag `port_mapping=false`); the node relies on hole punching and relays |
| STUN client | `internal/network/natcheck/stun.go` (uses `net.Interfaces()`) | as above; and v2 forbids STUN on carrier sockets anyway (wire.md §7.2) | OBSERVED_ADDR from authenticated peers only (flag `stun=false`) |
| mDNS | `internal/services/discovery/m_dns.go` (zeroconf) | multicast needs a lock on Android; not used by v2 | not built into mobile cores |
| Online GeoIP lookup | `pkg/api/node/geoip.go` | forbidden by wire.md §1 everywhere | built-in offline database |
| BadgerDB | `pkg/node/node.go` (`MemTableSize` 8 MiB, `BaseTableSize` 8 MiB, `ValueLogFileSize` 16 MiB, default caches and memtable count) | default block and index caches and several memtables use tens to hundreds of MiB; mobile apps are killed for memory | mobile options from flag `mem_cap_mb`: 1–2 memtables of 4 MiB, block cache ≤ 8 MiB, index cache ≤ 4 MiB, value log 16 MiB, compaction with 1 worker; storage code must keep working with these values (its repair tools already take the table size as a parameter) |
| Windows screen capture (WGC) and Media Foundation encoder | `echofog-desktop-oss/internal/nativecap/*_windows.go` | Windows only; app layer, not core | Android: `MediaProjection` + `MediaCodec` in the app, encoded units passed to the core's call service through the binding; iOS: ReplayKit + VideoToolbox |
| WebRTC loopback bridge (pion) | `internal/services/call/bridge/bridge.go` | exists to connect a desktop WebView; heavy for mobile | optional behind a build tag; mobile apps feed and receive encoded media units directly through the binding |
| Windows-only file helpers | `internal/services/filexfer/{diskfree,motw}_windows.go` | Windows only | already tag-separated |

### 1.3 The binding API (`mobile/`, T12.1)

The package `echofog-core-oss/mobile` is the thin binding of §1.1. It builds the same stack as the
desktop (runtime, links, conversations, groups) as an `internal/v2/app.App`, imports neither
`pkg/node` nor the v1 network trees (checked by a test and by the AD1 boundary step of CI), and
exposes only gomobile types:

| Call | Meaning |
|---|---|
| `Start(configJSON, Callbacks, SecretStore) error` | starts the node; one node at a time. `configJSON`: `data_dir` (required), `mnemonic` (optional, the app owns the phrase), `platform`, `low_power`, `metered`, `mem_cap_mb`, `ephemeral` (throwaway account, tests), `background` (the lifecycle state to start in: `foreground` when empty, `limited`, `suspended`; another value fails the start). A start that fails closes what it opened |
| `Stop() error` | stops the node and closes the store; safe when nothing runs |
| `Call(command, argsJSON) (string, error)` | `argsJSON` a JSON object or empty: one domain command, the result is JSON (Go field names of the app layer's types), an unknown command, an unknown argument field or anything after the object is an error; a JSON array: the generic call below. A panic inside the call is returned as an error |
| `NetworkChanged() error` | the app reports a network change; the core asks `LocalAddrs` again, forgets the marks of the old network, moves live sessions (wire.md §8.2) and looks at its mailbox queues at once |
| `Background(state) error` | `foreground`, `limited` or `suspended` (§2 `background`); a change ends the pause of the mailbox fetch loop |
| `FetchOnce(timeoutSeconds) error` | one fetch of the mailbox queues that returns when it is over, for a job the system schedules while the app keeps no connection. The limit is 25 s when not positive and at most 120 s. A suspended node is `limited` for the fetch and a few seconds after it, within the limit, so that receipts and the outbox can leave (best effort); then the state of `Background` holds again |
| `NewMnemonic() (string, error)` | a new 12-word recovery phrase, for the app to show and keep |
| `HasAccount(dataDir) (bool, error)` | whether `dataDir` holds a sealed account; an error means it cannot be told, and no account may be made then |
| `CheckPhrase(phrase) string` | what is wrong with a typed phrase: empty, `count:N` (N words, not 12 or 24), `word:I` (the I-th word is not in the list) or `checksum` |
| `CreateAccount(dataDir, phrase, SecretStore) error` | seals the phrase (normalized) as the account. Refused while a node runs, without a `SecretStore`, where an account is, or for a phrase `CheckPhrase` refuses; an account is never replaced. A phrase with an extra BIP-39 passphrase is not supported |
| `DescribeCall(method, value) (string, error)` | for the host's question before `AddBootstrapNode`, `AddContactByKey`, `JoinInvite` or `JoinGroup` (below): JSON `kind`, `address`, `node` (8 hex digits), `replaces`, read by the parser that will act on `value`; nothing is dialed, and what the call would refuse is refused here |
| `Callbacks.Protect(fd)`, `Callbacks.LocalAddrs()`, `Callbacks.OnEvent(json)` | the `protect`, `local_addrs` flags of §2, and the events |
| `SecretStore.Wrap(secret, entropy)`, `SecretStore.Unwrap(blob, entropy)` | the `secret_store` flag of §2 |

Commands today: `self`, `status`, `report`, `contacts`, `set_alias`, `delete_contact`, `block`,
`unblock`, `link_preview`, `add_by_link`, `access`, `conversations`, `chat_history`, `chat_send`,
`set_country` (`country`: two letters, `none`, or empty for automatic; kept and applied at every start),
`entry_join` (`entry`: one line of an entry node; the result is `joined`).

**A node without a listener** (a phone) is hidden: it has no public card, and `access` gives the contact
link that leads through its entry node (drafts/reach-card.md).

**Entry node** (a stand-in until the binding has the entry list and the connection keeper): one line is kept
in the sealed store, the last that `entry_join` joined or `AddBootstrapNode` took (that one keeps its line
at once, before it has joined). The binding waits for the end of the live session with its node and dials
as soon as it ends; a session that ends within 10 s waits for a pause first, which doubles from 2 s to
5 min, as do dials that bring nothing. It also dials after a start, after `NetworkChanged`, when
`Background` allows dialing and before the fetch of `FetchOnce` (with half of its time at most), and looks
every 15 s as a fallback. A suspended node dials only for a fetch.

**Generic call.** When `argsJSON` is a JSON array, `command` names a method the screens use and the array
holds its arguments in order, as the desktop frontend calls its Wails binding, so that the same frontend
runs in a web view. Only a name on the binding's allow list runs: the list maps names to functions, no
method is looked up by name, and any other name is refused. The number of
arguments must match, an unknown field of an object is an error (stricter than Wails), and the array is at
most 4 MiB. A listed method MUST NOT take or return a recovery phrase or a private key, and MUST NOT take
a file path chosen by the page. The result is the method's result as JSON (`null` when it has none); the
method's own error is returned unchanged.

**The list today** is what the desktop's screens of login, contacts, direct chats and spaces call, and the cards
of the way into the network, with the names and shapes of the desktop's `App`
([android-bridge-contract.md](../../design/android-bridge-contract.md), "Open on Android"). Of the entry node
names `CheckBootstrapNode` checks the kept line only: it dials, and the line chooses the address. Before
`SetCountry`, `AddBootstrapNode`, `RemoveBootstrapNode`, `AddContactByKey`, `JoinInvite`,
`AcceptMessageRequest`, `JoinGroup`, `LeaveGroup`, `RemoveGroupMember`, `TransferGroupOwnership` and
`RevokeContactLink` reach the core the host MUST ask the user in a dialog of its own, whose words the page
cannot choose.

**Making the account.** The host shows and takes a recovery phrase on its own secure native screens, with
the functions above; a phrase never passes the page or the generic call. Until there is an account the host
MUST NOT start the node (`Start` would make one by itself).

**Identity.** Without `mnemonic` the account phrase is made once and sealed by `SecretStore.Wrap`
(entropy `echofog/mobile/identity/v1`) into `data_dir/identity.sealed`; the next start unwraps it. The phrase
is never written in clear. Without a `SecretStore` and without a `mnemonic` (and not `ephemeral`) `Start`
fails: nothing would be kept. The device keys are random and live in the sealed store (K1).

**Events.** `OnEvent` gets one JSON object per event: `source` (`node`, `app`, `chat`), `kind`, and the
fields of the source (`message`, `at`, `notice`, `text`, `ref`, `rev`, `fresh`). Events carry no address,
key, link or message text. An event the screens listen to also carries `event` (the desktop's name) and `data`:
`conv:change` with `ref`, `rev`, `reload` and `ids` (message IDs), `message:state`, `peer:state`,
`group:event` (IDs and kinds only), `v2:link` with nothing, and `efbridge:resync` after events were lost. The
page reads what changed by call. They are delivered from one goroutine, in order, through a queue of 64: a slow
or stuck callback loses the oldest events and never blocks the core or `Stop`; a panic in the callback is
caught.

**Message signals.** Two events are fixed texts with nothing in them but these two fields:
`{"kind":"message.new","source":"chat"}` and `{"kind":"message.request","source":"chat"}`. They tell the app
that there is something to notify the user of, without saying what. A signal follows the `chat.changed` event
of a change that brings a message of somebody else which is new to the reader, at most 7 days old by its
sender's clock (the time a mailbox keeps an item), not silenced by the chat's local settings, in a chat that
has unread messages (or a reply in a followed thread). It is `message.request` when the chat is a stranger's
request the user has not answered, and the app SHOULD show that without sound or vibration; otherwise it is
`message.new`. A message that names the user (or answers in a followed thread) in a chat the user silenced is
`{"kind":"message.new","source":"chat","loud":true}`: the app MAY sound for it, and shows the same fixed
text, never the sender or the text. A blocked sender gives no signal. Recent history that arrives after joining a group can give
one signal. The queue of events may drop a signal like any other event.

**Not in this task:** `tun_fd`, calls, files/2, exit, the memory-lock fallback of §1.2 (all later tasks).
No wire format changes.

## 2. Capability profile and flags

The app starts the core with a **profile** and explicit **flags**. The profile sets defaults; each flag
overrides one behaviour. Every flag is local policy: the peer sees only legal v2 behaviour (timing,
which roles are offered, which addresses are listed), never a different wire format.

`platform = android | ios | desktop | server`

| Flag | Values (mobile default) | Behaviour | Why it stays wire-compatible |
|---|---|---|---|
| `low_power` | on/off (on when the OS reports battery saver) | idle keepalive `uniform(40, 55)` s instead of `uniform(12, 24)` s; DHT bucket refresh every `uniform(45, 75)` min instead of 10–15; lazy PEX only when below 4 peers; no idle padding; no background relaying | keepalive stays below the 60 s path timeout (wire.md §7.1); refresh and PEX timing are local (dht.md §5, services.md §3); `idle-padding` is a feature the node simply does not offer |
| `metered` | on/off (from the OS) | no files/2 prefetch, no relaying for others, DHT republishing only of the node's own records, call video capped by the app | only what the node offers changes; all v2 messages are optional to send |
| `roles` | subset of {`relay`, `exit`, `mailbox`, `dht-server`} (empty on mobile) | the node offers only these; card flags and `services` list only them | cards and service lists are how roles are announced (objects.md §3); a node without `dht-server` still issues DHT queries |
| `background` | `foreground`, `limited`, `suspended` | `limited`: keep one session to a guard or mailbox relay, close others, rely on mailbox/2 FETCH with `wait`; `suspended`: close sessions with GOAWAY; on resume, fetch from mailboxes | GOAWAY, FETCH and reconnects are normal v2 behaviour. A push or wake-up path through the mailbox relay (feature `wake-push`, reserved, registries.md §5) comes later |
| `tun_fd` | file descriptor or −1 | the core reads and writes IP packets on this descriptor (Android `VpnService.establish()`; iOS packet flow through a callback) instead of creating a TUN device | TUN is local; the exit sees ordinary exit/2 streams |
| `protect` | callback | every peer socket is protected before use, so the core's traffic bypasses its own VPN | local |
| `local_addrs` | callback | the app reports local addresses and network changes (replaces `net.Interfaces()`) | addresses still reach peers only through cards, OBSERVED_ADDR and hole punching |
| `port_mapping` | on/off (off) | on: the router is asked to forward the port of a public listener; never for a loopback one, in a hidden node or behind a proxy. Off: UPnP, NAT-PMP and PCP disabled | port mapping is invisible to peers |
| `birthday` | on/off (off on every platform; it also needs the switch of services.md §6.4.1) | no birthday punching: no extra sockets and no spray datagrams, `nat` and `mode` omitted from PUNCH_OFFER | the offer fields are additive (services.md §6.4.1) |
| `stun` | on/off (off) | no STUN from any socket; public address from OBSERVED_ADDR only | already required for carrier sockets (wire.md §7.2) |
| `mem_cap_mb` | integer (Android: 128, iOS extension: 40) | BadgerDB options of §1.2; DHT cache ≤ 200 records; routing table limited to 32 buckets' worth of cards in memory, the rest on disk; at most 32 sessions, 16 relay circuits | sizes of local caches and session counts are not on the wire; refusals use the normal REJECT/CLOSE codes |
| `udp` | `full`, `restricted`, `blocked` | `restricted`: no GSO/recvmmsg/ECN, smaller noise3 padding range; `blocked`: only TCP suites (`reality2-tcp`, `ws2`) and relays | suite choice from the card is already the initiator's (wire.md §1) |
| `secret_store` | callback | wraps and unwraps the at-rest key with the platform keystore | local (L6) |

A mobile node never sets `role = server` and never runs a public listener for strangers; it accepts
inbound sessions from peers that know its peer card (after hole punching or through relays).

## 3. What mobile never changes on the wire

A phone is a full v2 peer:

- the same L0 suites with the same formats (noise3, reality2-quic, reality2-tcp, ws2), the same L1
  handshake suites, the same frames, features, services and service versions;
- the same signed objects (it has an account key, a device key and a device list like any node);
- it may decline to offer roles, features and services, as any node may; it MUST NOT shorten,
  reorder or omit anything that a message format requires, and MUST NOT accept weaker cryptography;
- timers stay within the bounds other documents set (for example keepalive below 60 s);
- memory caps never cause a different encoding, only refusals with the normal codes.

## 4. Testing

- **CI build.** Every change to the core is built for android/arm64 and android/amd64 with
  `CGO_ENABLED=0` (`go build` with that setting proves there is no cgo; `go vet` runs with the default
  toolchain settings, because on Go 1.27.3 `go vet` for android/amd64 fails with `CGO_ENABLED=0` while
  the build succeeds) and with
  `gomobile bind` for Android, and for ios/arm64 through `gomobile bind`, which links with the external
  linker the Go toolchain requires for iOS. A build failure fails CI. A check verifies that no EchoFog
  package imports `"C"`, lists every file with a build tag, and verifies that each tagged file has a
  fallback for android and ios (the builds themselves prove it compiles).
- **Conformance under the mobile profile.** The conformance test suite (the vectors in
  [vectors/](vectors/) and the interoperability tests between two nodes) runs twice: with the
  `desktop` profile and with `platform=android` and the mobile defaults of §2 (`low_power`, `metered`,
  no roles, `udp=restricted`, `mem_cap_mb=128`, best-effort memguard, no STUN or port mapping). Both
  runs must produce identical wire bytes for every deterministic vector and must interoperate with a
  desktop node.
- **Device runs.** Before a mobile release, an Android build runs on a real device and on the
  emulator (android/amd64) against desktop and server nodes: handshake, chat, mailbox fetch after
  suspension, hole punching, and the exit with a `VpnService` descriptor.
