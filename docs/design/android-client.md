# Android client (protocol v2): architecture

Status: draft 1, 2026-11-30. Wire format: no change. Binding rules: `docs/protocol/v2/platforms.md`.
Marks: **[code]** is in the tree today, **[plan]** is not written, **[check]** is an assumption that must
be verified on a device or an SDK (there is no Android SDK on the build machines; nothing ran on a phone).

## 1. Layers

| Layer | What it is | State |
|---|---|---|
| Core | Go, `echofog-core-oss/internal/v2/…`, the same code as the desktop | [code] |
| Binding | `echofog-core-oss/mobile` (gomobile bind): `Start`, `Stop`, `Call`, `NetworkChanged`, `Background`, `Callbacks`, `SecretStore`. One facade; no second one | [code] |
| Host | Kotlin: one Activity, WebView, foreground service, notifications, Keystore, link intents; `VpnService` later | [plan] |
| UI | the Svelte frontend of `echofog-desktop-oss/frontend`, the same build, assets inside the APK | [plan] |

Native code is only what the web view cannot do. Screens are not written twice.

The binding imports neither `pkg/node`, `pkg/api/node` nor the v1 network trees (AD1, AD8, platforms.md
§1.3); a test and a CI step keep it so.

## 2. Bridge

### 2.1 The contract the frontend uses

The desktop binds only the Wails `App` struct (`echofog-desktop-oss/main.go`), not `NodeApi`. The frontend
calls it through `frontend/src/lib/api.js` (a proxy over `window.go.main.App`) and subscribes with `on()`;
a few files still reach `window.go` or the Wails runtime directly. **The contract of the bridge is the
`App` method names the frontend really calls, with positional JSON arguments → JSON result or error
text, and event name + JSON payload.** So the web view bridge takes the place of Wails and screens do not
change. The 260 names and what stands behind each: [android-bridge-contract.md](android-bridge-contract.md).

### 2.2 Call

`Call(command, args)`:

- `args` is a JSON **array**: a generic call of the allowed method `command` of the bridge target, arguments
  in order, as the Wails binding takes them. Results are encoded as Wails encodes them.
- `args` is a JSON **object** (or empty): the named commands of platforms.md §1.3, unchanged.

Rules of the generic call (`mobile/internal/bridge`, [code]):

- **Allow list only.** The list is a map of names to function values: no lookup of methods by name on an
  object, so nothing that is not written in the list can be reached, a misspelled method does not compile,
  and the linker can still drop unused methods (`reflect.MethodByName` with a run-time name would stop it).
  Adding a line is a reviewed change. **Today the list is empty** (§2.3): every generic call is refused.
- Never listed: methods that return or take a recovery phrase or private key, wallet and payment, VPN/exit
  (until their task), file system paths chosen by the page, process control.
- Arguments: exact count, at most 4 MiB together; unknown object fields are refused. A function with a
  callback, channel or variadic parameter cannot be listed. `null` becomes the zero value, as in Wails.
- A panic of a method becomes an error. The bridge's own errors repeat no argument and no panic value. A
  method's own error passes unchanged (the screens read it), so a listed method must keep secrets out.
- A method that takes a `context.Context` first gets the 30 s of the command. One that does not is not
  bounded, and `Stop` waits for it: check this when a line is added.

Why an allow list: the web view shows text written by other people. A script injection must not reach
anything but what the screens need.

### 2.3 What answers: extract the protocol 2 backends (decided 2026-11-30)

`NodeApi` is built over the v1 node (`NewNodeApi(*pkg/node.Node)`) and its protocol 2 backends live in
`pkg/api/node/backends_v2_*.go`, not in `internal/v2/app` as AD6 intended. Rejected: `mobile` importing
`pkg/api/node` (breaks AD1, AD8 and `TestBindingDependsOnNoV1Node`; v1 tree and wallet in the APK) and a
second hand-written facade over `app.App` (two DTO mappings that drift). Chosen: one implementation in a
package without `pkg/node`, used by both apps. Task E19-2, **after the reachability branches are merged**
(they write in `pkg/api/node`).

- **Package** `echofog-core-oss/pkg/api/v2api`. Not `pkg/api/v2`: tools read a trailing `/v2` as a major
  version and guess the package name `api`.
- **Boundary:** the domain interfaces of `backends.go` (`net`, `contact`, `chat`, `group`, `file`, `call`),
  exported from `v2api`. `NodeApi` delegates to them as today; `mobile` lists their methods in the table.
  The v2 backends already reach the core through interfaces (`v2App`, `v2Messenger`, `v2Calls`,
  `v2GroupCalls`) that `app.App` and the runtime satisfy. The VPN backend stays with `NodeApi`.
- **In the way:** DTO types move too (aliases stay: `type ChatMessage = v2api.ChatMessage`); five names of
  `pkg/node` used by the backends (`PassDevice`, `SiteCheck`, `DefaultPrivacy`, `WhoEveryone`,
  `WhoNobody`) move to a leaf package, aliased back; `backends_v2_egress.go` imports `internal/config`
  and `internal/network`, so it goes last or stays on the desktop.
- **Order**, one branch each, all green after each: (1) leaf types, interfaces, DTOs, pending stub, no
  logic change; (2) chats and files (`_chat`, `_file`, `_msg`); (3) groups; (4) network and contacts
  (`_net`, `v2_bootstrap`, `v2_ring`, `v2_notices`); (5) calls with door, overlay, throws, stage; then the
  group B methods of each domain.
- **Desktop stays whole:** a branch only moves and exports, behaviour changes go elsewhere; the
  `backends_v2_*_test.go` move with their files; after `wails generate` the method set of `App` is the same
  (namespaces in `wailsjs/go/models.ts` do change); desktop `go test`, `npm test`, `npm run build`.
- **Boundary test**, first branch: `go list -deps ./pkg/api/v2api` has no `pkg/node`, `pkg/api/node`,
  `internal/p2p` or `internal/proto`; the test of `mobile` keeps covering the whole binding.
- **Size:** about 4 200 lines of backends and 3 800 of their tests, 330 of interfaces, plus the DTOs; five
  or six branches (B, sonnet). Identity on the phone stays on `SecretStore`, not on `Login`/`Register`.

### 2.4 Events

`OnEvent(json)`: one object, one goroutine, in order, queue of 64, the oldest is dropped, a panic is
caught [code]. Today: `{source, kind, …}`. [plan] every event the screens consume also gets `event` (the
desktop name: `conv:change`, `new_message`, `message:state`, `peer:state`, `file:transfer`, `group:event`,
`call:*`, `app:notice`, `link:open`) and `data` (the desktop payload). The payload mapping moves with the
domain that owns it. A dropped event must be harmless: after a gap or a resume the page reloads by
revision, it never rebuilds state from events alone. Unlike desktop payloads, notification text is built
by the host from a call, not carried in node or app events (platforms.md §1.3).

### 2.5 Web view hardening [plan]

Assets only from the APK; no network loads (CSP and `shouldInterceptRequest`); `allowFileAccess` and
content access off; the bridge answers only the main frame of the app's own origin (a message channel with
an origin check, not `addJavascriptInterface` open to every frame **[check]**); external links open in the
system browser after confirmation; debugging off in release; the phrase screen sets `FLAG_SECURE`.

## 3. Background

No Google services (no FCM): a push service would see who gets messages and when, and is blocked or
absent on part of the target phones.

| App state | Process | Core state | Delivery |
|---|---|---|---|
| on screen | Activity | `foreground` | live sessions; mailbox long-poll 30 s |
| call, voice room, file transfer | foreground service with a notification | `foreground` | live |
| "stay connected" (user opt-in) | foreground service | `limited` | one session to a mailbox relay or guard; queues every 5 min, no long-poll [code] |
| default in background | no service; periodic work, 15 min minimum, run late in Doze **[check]** | `Start` → `foreground` → fetch → `suspended`/`Stop` | delayed, honest wording in the UI |
| killed or force-stopped | none | none | on next start, from the mailbox (items live 7 days) |

- Service types **[check on the target SDK]**: calls `phoneCall` with `microphone`/`camera`; transfers
  `dataSync` (time-limited since Android 15, so a long transfer must resume); "stay connected" needs its own
  type (`remoteMessaging` or `specialUse`) and a store policy check.
- A microphone or camera service starts only while the app is visible. An incoming call therefore rings only
  while the process lives; with periodic delivery it becomes a "missed call". The UI says so.
- [plan] one-shot `FetchOnce(timeout)` in the binding for periodic work: start, drain the queues, report,
  stop. `Start` today has no "fetch finished" signal.
- Battery budget, to be measured on two real phones, a failure blocks the release: default mode ≤ 2 % per
  24 h idle; "stay connected" ≤ 1 % per hour idle on Wi-Fi; 10 min voice room and 1 h group chat measured
  and reported. `low_power` follows the system battery saver, `metered` follows the network [code flags].

## 4. Keys

- The account phrase is generated once and sealed by `SecretStore.Wrap` with the entropy
  `echofog/mobile/identity/v1` into `data_dir/identity.sealed`; without a store and a phrase `Start` fails
  [code]. Device keys are random and live in the sealed store; a new install is a new device [code].
- Host `SecretStore` [plan]: AES-256-GCM key in Android Keystore, not exportable, StrongBox when present,
  a fresh IV per wrap, the entropy as additional authenticated data. No user authentication on this key by
  default: background fetch must open it. An app lock (biometry) is a separate UI gate.
- Backups: `data_dir` is excluded from cloud backup and device transfer. A restored blob without its
  Keystore key must not open.
- Lost or invalidated Keystore key: `Start` fails with "the keystore did not open the account". The host
  never deletes data by itself and never makes a new account silently; it offers recovery by phrase.
  **Gap:** a phrase in the config is used but not sealed, and the old store opens only with the same
  account. A recovery path (seal the entered phrase, replace the blob atomically) is a task [plan].
- The phrase passes to the page only on an explicit "show" or "restore" screen, through its own binding
  calls, never through the generic call. Java and JavaScript strings cannot be wiped; keep their life short.
- Memory locking: `internal/v2/secret` probes once, and below 256 KiB of `RLIMIT_MEMLOCK` keeps secrets in
  ordinary memory, wiped on destroy; it never reaches the memguard panic [code]. The app must show "memory
  protection reduced" [plan: no event for it in the binding yet]. **[check]** on a device that nothing else
  linked into the library calls memguard directly.

## 5. Memory

`mem_cap_mb` defaults to 128 on Android [code]; it sizes the store, DHT cache, sessions and circuits
(platforms.md §2). The web view lives outside this budget. The host passes 96 on low-RAM devices **[check]**.
On `onTrimMemory` the host moves to `limited`. Gate before release: process memory after 1 h in a group,
measured and reported; only `arm64-v8a` in the release package, `x86_64` for the emulator.

## 6. Network

- `ConnectivityManager.registerDefaultNetworkCallback` → debounce 1–2 s → `NetworkChanged()`; the core asks
  `LocalAddrs()` again (from `LinkProperties`), forgets marks of the old network and moves sessions [code].
- `net.Interfaces()` fails on Android 11+; addresses come only from the callback [code].
- NAT and cellular: CGNAT is normal, so port mapping and STUN are off, `udp=restricted` [code default];
  paths come from hole punching and relays; keepalive stays under the 60 s path timeout. UDP blocked →
  TCP suites and relays. Expect calls between two phones on cellular to be relayed.
- `metered`: no file prefetch, no relaying for others, video capped by the app. A phone takes no roles and
  runs no public listener.
- DNS and IPv6-only carriers (NAT64) **[check]** on a device.
- The core does not yet detect the country (no GeoIP data in the binding, `countryOf` returns unknown, which
  keeps noise3 off). Without it the cross-border suite choice is not made: a task before the pilot.

## 7. Media

Calls and voice rooms use WebRTC of the web view first (microphone and camera permissions, audio focus,
Bluetooth, screen stays on). How the page reaches the call core without the desktop loopback bridge (pion,
behind a build tag on mobile, platforms.md §1.2) is not decided: task E19-7. Watched streams: 1080p layer.

## 8. Not in the MVP

VPN (`VpnService`, `tun_fd`) and exit; wallet, payments, vouchers; broadcasting a stream or the screen from
the phone; relay, mailbox or DHT-server roles; birthday punching under battery saver; iOS; Google Play (first:
an APK from the project site); a second identity per device; multi-device sync.

## 9. Tasks, E19 revision 2

Classes: A security or architecture, B core and binding, C screens. Order is the dependency order.

| ID | Task | Class | Model |
|---|---|---|---|
| E19-1 | binding: generic call over `Call` with an empty allow list (this change) | B | sonnet |
| E19-2 | after cand11: extract `pkg/api/v2api` (§2.3); then fill the list domain by domain, events with desktop names | B | sonnet |
| E19-3 | build: `gomobile bind` (arm64, amd64), `.aar` in CI, size and `-checklinkname` check, memlock and memory probe on an emulator | B | sonnet |
| E19-4 | Keystore `SecretStore`, backup exclusion, recovery by phrase, "memory protection reduced" notice | A | sonnet, architect review |
| E19-5 | background: service types, "stay connected", periodic `FetchOnce`, local notifications, battery measurement | A | sonnet, architect review |
| E19-6 | web view host and bridge hardening (§2.5), links and intents, network callback | A | sonnet, architect review |
| E19-7 | spec: calls and voice rooms on Android (media path, permissions, ringing) | A | architect |
| E19-8 | transport switch in `api.js` (including direct `window.go` users), hiding desktop-only features | C | haiku |
| E19-9 | narrow layout under 640 px, touch, keyboard and safe area, screenshots 360/412 dp, both themes | C | haiku |
| E19-10 | country detection in the binding (offline data, size budget) | B | sonnet |
| E19-11 | device run: two phones on different carriers — join by link, group, voice room, offline recipient, file, 1:1 call with the desktop; memory and battery | owner | — |
