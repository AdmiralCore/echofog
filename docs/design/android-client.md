# Android client (protocol v2): architecture

Draft, 2026-11-30; no wire change; binding rules: platforms.md. **[code]** is in the tree, **[plan]** is not
written, **[check]** needs a device or an emulator (first runs on an emulator: ANDROID-RUN-1, ANDROID-UI-1).

## 1. Layers

| Layer | What it is | State |
|---|---|---|
| Core | Go, `echofog-core-oss/internal/v2/…`, the same code as the desktop | [code] |
| Binding | `echofog-core-oss/mobile` (gomobile bind): `Start`, `Stop`, `Call`, `NetworkChanged`, `Background`, `Callbacks`, `SecretStore`. One facade; no second one. Calls of two are in it: the media bridge (pion) is part of the build, with `third_party/anet` instead of the module that needs `linkname` | [code] |
| Host | `echofog-android-oss`: Activity with WebView, native account screens, foreground service, Keystore, message notifications; Java, built without Gradle; link intents to come | [code], run on an emulator |
| UI | the Svelte frontend of `echofog-desktop-oss/frontend`, the same build, assets inside the APK; `src/lib/android` stands in for the Wails runtime | [code] |

The binding imports no `pkg/node`, `pkg/api/node` or v1 network tree (AD1, AD8; a test and a CI step).

## 2. Bridge

### 2.1 Contract

The desktop binds only the Wails `App` struct, not `NodeApi`. **The contract of the bridge is the `App`
method names the frontend calls, with positional JSON arguments → JSON result or error text, and events.**
The web view bridge takes the place of Wails, so screens do not change. Most calls go through
`lib/api.js`; two stores import `@wailsjs/go/main/App` and some files reach `window.go`: the Android build
replaces all three paths. The 298 names and what stands behind each:
[android-bridge-contract.md](android-bridge-contract.md).

### 2.2 Call (`mobile/internal/bridge`, [code])

`Call(command, args)`: a JSON **array** is a generic call, arguments in order; an **object** (or empty) is a
named command of platforms.md §1.3, unchanged.

- **Allow list only** (the page shows other people's text; an injected script must reach only what screens need):
  a map of names to functions. No method is looked up by name on an object, so nothing unlisted is reachable, a
  missing function does not compile and unused methods can be dropped by the linker. Adding a line is a reviewed
  change. **Today:** the methods of the first screens (platforms.md §1.3), four of them confirmed by the host.
- Arguments: exact count, at most 4 MiB; `null` becomes the zero value. Unknown object fields are refused,
  stricter than Wails (decided): what a screen sends is fixed when its name is listed, with a test per name.
  A function with a variadic parameter, or a callback, channel or non-empty interface anywhere in an
  argument type, cannot be listed.
- A panic in `Call`, named commands included, becomes an error (not one in a goroutine it starts). While `Stop`
  waits for calls in flight, new calls are refused at once. The bridge's errors repeat no argument or panic value;
  a method's own error passes unchanged, so a listed function must keep secrets out of it.
- A first `context.Context` gets the 30 s of the command; other functions are unbounded and `Stop` waits.
- **A listed entry is an adapter with the signature of `App.X`, never a backend method as it is.**
  Backends take paths (`SendFile(peer, path)`, `GroupSnapshotImport`/`Export`, `FileTransferPath`):
  a page that passes paths could read and send any file of the app. As on the desktop
  (`app_filetickets.go`), the host picks files with the system picker and gives the page a one-use
  ticket; the risky-type check stays.
- Never listed: a phrase or private key in or out; wallet, payments, vault; VPN and exit; process control.

### 2.3 What answers: extract the protocol 2 backends (decided 2026-11-30)

The protocol 2 backends live in `pkg/api/node` (not in `internal/v2/app`, as AD6 intended), and `NodeApi`
is built over the v1 node. Rejected: `mobile` importing `pkg/api/node` (breaks AD1, AD8; v1 tree in the
APK) and a second facade over `app.App` (two DTO mappings that drift). Chosen: one implementation in a
package without `pkg/node`, used by both apps. Task E19-2, **after the reachability branches are merged**.

- **Package** `echofog-core-oss/pkg/api/v2api`. Not `pkg/api/v2`: tools read a trailing `/v2` as a major
  version and guess the package name `api`.
- **Boundary:** the domain interfaces of `backends.go` (net, contact, chat, group, file, call), exported
  from `v2api`; `NodeApi` delegates as today. The v2 backends already reach the core through interfaces
  (`v2App`, `v2Messenger`, `v2Calls`, `v2GroupCalls`). The VPN backend stays on the desktop.
- **In the way:** (a) `v2NetBackend` holds `api *NodeApi` for saved settings, proxy and anonymous mode:
  replace it with a small host interface; (b) `Attach*`, stage, door and group B are `*NodeApi` methods:
  their bodies move behind the interfaces, thin delegates stay; (c) `v2_bootstrap.go` needs `v2Stack` and
  `v2Settings` of `v2_runtime.go`, `v2_ring.go` calls `GetPrivacy`; (d) DTOs and helpers live in other
  files (`clipStream`, `snapTiles`, `slotDTO`, `linkRe`, `thumbOK`, `ParseCallInvite`,
  `updateV2Settings`, `v2LinkStatus`); DTOs leave aliases behind; (e) `pkg/node` names used by backends
  (`PassDevice`, `SiteCheck`, `DefaultPrivacy`, `WhoEveryone`, `WhoNobody`) move to a leaf package,
  aliased back; (f) `backends_v2_egress.go` holds `v2NetBackend` methods and imports `internal/network`,
  which reaches `internal/proto`: first move what it needs to a leaf package (AD2), or keep these
  methods on a desktop type that embeds the moved one. `backends.go` keeps building the v1 backends.
- **Order**, one branch each, green after each: (1) host interface and leaf types, in place; (2) interfaces,
  DTOs, helpers, pending stub; (3) **first domain: bootstrap and connection keeper** (E19-2a, §3);
  (4) chats and files; (5) groups; (6) network, contacts, ring, notices, egress; (7) calls, door, overlay,
  throws, stage, whisper; then each domain's group B methods.
- **Desktop stays whole:** a branch only moves and exports; tests move with their files; after
  `wails generate` `App` keeps its methods (namespaces in `models.ts` change); `go test`, `npm test`, build.
- **Boundary test** from branch 2: `go list -deps ./pkg/api/v2api` has no `pkg/node`, `pkg/api/node`,
  `internal/p2p`, `internal/proto`; the test of `mobile` keeps covering the whole binding.
- **Size:** backends 4 200 lines (tests 3 800) plus interfaces, DTOs, helpers: expect 5–6 thousand lines
  moved without tests, six branches or more (B, sonnet).

### 2.4 Events

`OnEvent(json)`: one goroutine, in order, queue of 64, the oldest is dropped, a panic is caught [code]. Today:
`{source, kind, …}`. **Decided:** an event is a signal (desktop name, reference, revision) [plan]; no message text
or link goes on the event bus (platforms.md §1.3), although the desktop `conv:change`, `new_message` and
`link:open` carry them: the transport reads the data with `Call`. A dropped event must be harmless: after a gap or
a resume the page reloads by revision.

### 2.5 Host hardening

- [code] Assets only from the APK, no file or content access, a message channel to the main frame of the app's
  origin (**[check]**), only arrays reach `Call`, links open after confirmation, no backup, no release debugging.
- [plan] Only the launcher and link activities are exported; `PendingIntent`s are immutable. A link from outside
  opens a preview and acts only after a tap. Calls that weaken protection (anonymity, proxy, access mode, bootstrap
  nodes) need a native confirmation ([code]: country, entry node, new contact). No message text on the lock screen by default, no links or secrets in logcat.

## 3. Background and delivery without Google

No FCM (a push service sees who gets messages and when, and is blocked or absent on some target phones). The
binding has a stand-in for the entry list and keeper (`mobile/keeper.go`: one kept entry, platforms §1.3);
without it nothing reached a new process on a device (ANDROID-RUN-1). E19-2a replaces it with the shared domain.

| App state | Process | Core state | Delivery |
|---|---|---|---|
| on screen | Activity | `foreground` | live sessions; mailbox long-poll 30 s [code] |
| hidden, "stay connected" (opt-in) | foreground service | `limited`, 30 s after hiding | one session; polls every 5 min while awake, plus the job [code] |
| hidden, without consent (default) | no service; a periodic job, 15 min, later in Doze **[check]** | `suspended`, lifted for a fetch | delayed [code] |
| killed by the system | made anew by the job | starts `suspended` | at the next job [code] **[check]** |
| force-stopped, or after a reboot | none | none | only when the app is opened (mailbox items live 7 days) |

- "Stay connected" is opt-in: asked once in a native dialog; changed by a switch in the settings (it only opens
  that dialog), the system's "settings in the app" or the notification's button. The core is never stopped
  while the process lives, only suspended (§4, memory lock) [code].
- The job (`JobScheduler`, battery not low) runs beside the service too (a service keeps no processor awake):
  network, then `FetchOnce`, which keeps a suspended core `limited` for 5 s more, for receipts and the outbox
  (best effort). A core starts in the state its config names; the fetch loop wakes on state and network changes.
- The event `message.new` holds nothing; a hidden window shows "New message". It means: another's message,
  7 days old at most (by the sender's clock), not silenced (`App.ChatAlert`), unread or in a followed thread,
  no blocked sender. A stranger's unanswered request is `message.request`: no sound or vibration [code].
- `limited` closes the other sessions once, even a call's [code]: not to be set during a call, room or
  transfer (none works on the phone yet). Service types **[check]**: now `specialUse`; calls `phoneCall` with
  `microphone`/`camera`; transfers `dataSync`. `low_power`, `metered` are read at `Start` only [code]. Battery
  gate on two phones: ≤ 2 % per idle day by the job, ≤ 1 % per idle hour on Wi-Fi when connected.

## 4. Keys

- Without a phrase from the app, one is made and sealed by `SecretStore.Wrap` (entropy
  `echofog/mobile/identity/v1`) into `data_dir/identity.sealed` (the file is synced before it takes its name, the directory
  after); without a store and a phrase `Start` fails, unless `ephemeral`. Device keys are random, in the sealed store [code].
- Host `SecretStore` [plan]: AES-256-GCM key in Android Keystore, not exportable, StrongBox when present,
  fresh IV, the entropy as additional data. No user authentication on this key (background fetch must open
  it); an app lock is a separate UI gate. `data_dir` is excluded from backup and device transfer.
- Lost key: `Start` fails; the host offers recovery by phrase and never wipes or renews an account silently.
- An account is made or restored on native `FLAG_SECURE` screens; a new one only after three words of the phrase
  shown are typed in [code]. **Gaps:** no call returns the sealed
  phrase, and a phrase from the config is not sealed: both need such screens and functions [plan], not the page.
- **Memory locking, open risk.** `internal/v2/secret` probes once, falls back to ordinary memory below 256 KiB of
  `RLIMIT_MEMLOCK` (Android often has 64 KiB) and reports `node.memory-protection` [code]. Other packages linked
  into `mobile` call memguard directly (`v2/chat/crypto`, `internal/crypto/x3dh` and `keymanager`,
  `internal/storage`, `wallet/tonwallet`). **A refused lock there can hang the process:** in memguard 0.23,
  refused while an enclave is being opened, the panic path blocks on a mutex the same stack holds; `recover` does
  not help. Seen on Windows, on `pilot3-cand9` too (repeated start and stop tests). On Linux with `ulimit -l 64`
  ten rounds of them pass. Not tried on Android: platforms.md §1.2 is not shown to hold (E19-3m).

## 5. Memory

`mem_cap_mb` (128 on Android by default [code]) sizes store, caches, sessions and circuits (platforms.md §2),
not the web view; 96 on low-RAM devices **[check]**. Release gate: process memory after 1 h in a group.

## 6. Network

- `registerDefaultNetworkCallback` → debounce 1–2 s → `NetworkChanged()`; the core asks `LocalAddrs()`
  again, forgets marks of the old network and moves sessions [code]. `net.Interfaces()` fails on
  Android 11+, so the host builds the list from `LinkProperties`.
- CGNAT is normal: port mapping and STUN stay off, `udp=restricted` by default [code]; paths come from hole
  punching and relays. UDP blocked → TCP suites and relays. Two phones on cellular will often be relayed.
- No country data in the binding: every address counts as across a border, so noise3 is never chosen [code];
  offline country data comes before the pilot. A phone takes no roles and has no public listener. `metered`
  turns off prefetch and relaying. NAT64 and IPv6-only carriers **[check]**.

## 7. Media

Calls and voice rooms use the web view's WebRTC first. How the page reaches the call core without the desktop
loopback bridge (pion, behind a build tag on mobile, platforms.md §1.2) is open: E19-7. Streams: 1080p layer.

## 8. Not in the MVP

VPN (`VpnService`, `tun_fd`) and exit; wallet, payments, vouchers (still linked until E19-3, unreachable from
the page); sending a stream or the screen from the phone; relay, mailbox or DHT-server roles; iOS; Google Play
(first: an APK from the site); multi-device.

**Build, checked 2026-11-30** (Windows, Go 1.27.3 forced with `GOTOOLCHAIN`, `x/mobile` as pinned in `go.mod`,
NDK r27d, JDK 17): `gomobile bind -target=android/arm64,android/amd64 -androidapi 26 ./mobile` works without
`-checklinkname=0`, `.aar` 41.8 MB; arm64 alone with `-ldflags="-s -w"` 11.7 MB (`libgojni.so` 35.7 MB).

## 9. Tasks, E19 revision 2
A: security or architecture; B: core and binding; C: screens. In dependency order.

| ID | Task | Class | Model |
|---|---|---|---|
| E19-1 | generic call with an empty allow list; panics in `Call`; `Stop` without the node lock (this branch) | B | sonnet |
| E19-3h | **memguard hang** (Windows: `go test ./mobile/` hangs since pilot3-cand10-2, run it on Linux): on Android, start/stop rounds, many chat sessions; does `Start` hang? | A | sonnet |
| E19-3m | memguard bypasses: every direct call goes through `internal/v2/secret`; run many sessions and start/stop cycles under 64 KiB | A | sonnet, architect review |
| E19-3 | `.aar` in CI, size budget, **take the wallet code out of the `.aar`** (`exit_gateway/core` → `tonwallet`, AD16) | B | sonnet |
| E19-2 | after cand11: extract `pkg/api/v2api` (§2.3); fill the list domain by domain; event signals (§2.4) | B | sonnet |
| E19-2a | first domain of E19-2: bootstrap and connection keeper in the binding (§3) | B | sonnet |
| E19-4 | Keystore store, backup exclusion, recovery by phrase, memory notice | A | sonnet, architect review |
| E19-4a | `identity.sealed`: fsync the file and its directory around the rename | B | sonnet |
| E19-4b | show the sealed phrase again: host-only call, `FLAG_SECURE` screen; seal a phrase given in the config | A | sonnet, architect review |
| E19-5a | `limited` keeps the sessions of a call, room or transfer | B | sonnet |
| E19-5 | background left: jobs after a reboot, power flags, battery measurement, device checks | A | sonnet, architect review |
| E19-6 | web view host, file tickets, hardening (§2.5), links, network callback | A | sonnet, architect review |
| E19-7 | spec: calls and voice rooms on Android | A | architect |
| E19-8 | Android transport in place of all three Wails paths (§2.1); hide groups D and E without a host | C | haiku |
| E19-9 | layout under 640 px, touch, keyboard, safe area; screenshots 360/412 dp, both themes | C | haiku |
| E19-10 | offline country data in the binding, size budget | B | sonnet |
| E19-11 | two phones, two carriers: join, group, voice room, offline recipient, file, call with desktop; memory, battery | — | owner |
