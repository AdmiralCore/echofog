# Nearby contacts without the internet (auto-lan)

Status: **application-layer format, version 1, draft for review, revision 1** (AUTO-1, specification only; no code
exists). Two contacts on one local network (home, dorm, office, campus) find each other and talk **with the external
internet completely off**: no DHT, no bootstrap list, no relay, no DNS. The connection itself is the ordinary v2
handshake over a local address; this document adds only **how a node learns that a contact is on the same link, and at
which port**, and **how two people become contacts when they meet**.

It adds **no frame, no proto field, no card field, no service and no registry number**. It adds three HKDF/HMAC labels
(§3.1, proposed; the TEO assigns them and records them in registries.md §7.5), one UDP port and one multicast group per
IP family (§4.1, proposed values). A node without this feature is unaffected (§10).

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted as described in
RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. Goals and non-goals

Goals: (G1) a contact is found on the link in at most ~35 s (every group of the beacon set goes out in every tick); (G2) a passive observer on the link, and a device that is
not a contact, learn **nothing in the content** that names a person, an account, a node or a version, and cannot link two
beacons by their bytes (§6; the on-link *traffic pattern* of a match is a stated residual, §6.3 R6); (G3) a hostile host cannot make a node send more bytes than it received, or make it dial off-link (§7); (G4) the
whole feature is one switch and is **off** where anonymity is promised (§8); (G5) a node's work and memory under flood
are bounded (§7.3).

Non-goals: hiding from the link itself that *some* EchoFog-like UDP traffic exists (§6.3); working through Wi-Fi client
isolation or a segment that drops multicast (§9); phones (platforms.md: multicast needs a lock on Android; not built into
mobile cores); Bluetooth or any non-IP link (AUTO-4); moving a session that already runs over the internet onto the
local path (the "nearby" mark is shown, nothing is re-dialed); marketing claims beyond §11.

## 2. Terms

| Term | Meaning |
|---|---|
| contact | an account that is **mutual**: this node has accepted it and it has accepted this node, and at least one handshake with its device has completed (so its `hs_key` is **bound**, objects.md §3.2) |
| `hsA`, `hsB` | the 32-byte X25519 static handshake keys (`hs_key`, akey stripped of its tag) of the two devices |
| `K_pair` | the pair key of two devices (§3.2); known only to them |
| epoch `e` | `floor(unix_time / 120)`: 2 minutes (a short epoch limits the replay window, §7.2; §12 Q7); the node's `Clock()` (no outside correction is assumed) |
| sender / listener | the node that sends a datagram / the node that acts on it; **the listener is the judge** of every limit |
| link | one directly attached IP subnet (or IPv6 link) of one interface |

## 3. Keys

### 3.1 Labels (proposed)

| Label | Use |
|---|---|
| `echofog/autolan/pair` | HKDF info of the pair key |
| `echofog/autolan/tag` | HKDF info of the per-epoch tag key |
| `echofog/autolan/seal` | HKDF info of the per-epoch sealing key |

Packet-kind bytes `0x42` (beacon), `0x50` (probe), `0x41` (ack) are inside HMAC/AEAD inputs only, never on the wire.

### 3.2 Pair key

```
dh      = X25519(own_hs_private, peer_hs_public)                     # same value on both sides
lo, hi  = the two hs public keys, bytewise ascending
K_pair  = HKDF-SHA-256(salt = lo ‖ hi, ikm = dh, info = "echofog/autolan/pair", L = 32)
K_tag_e  = HKDF-SHA-256(salt = u64be(e), ikm = K_pair, info = "echofog/autolan/tag",  L = 32)
K_seal_e = HKDF-SHA-256(salt = u64be(e), ikm = K_pair, info = "echofog/autolan/seal", L = 32)
dir(S→R) = 0x01 if hs_S > hs_R bytewise, else 0x00         # direction byte: sender's key against receiver's
```

Why this key: it needs **no new secret to store, no new message and no wire change**: both sides already hold each
other's bound `hs_key`. An outsider who knows both public keys (they are in public cards) cannot compute `dh`; a third
party who computes `X25519(own, hsB)` gets *its own* pair key with B, not `K_pair(A,B)`. Consequences (also §12 Q1):
`K_pair` changes when a device rotates `hs_key` (handshake.md §7.1), so a node derives keys for the peer's current and
`prev_hs` keys and for its own current and previous key (at most 4 pair keys per contact, listener side; the sender uses
the newest it knows). The compromise of an `hs_private` exposes this feature's tags together with everything else that
key protects; no new class of secret exists.

A node MUST NOT derive `K_pair` for a key that is not bound, for a blocked contact, or for a contact that is not mutual.
A node holds `K_*` only in memory (the `secret` wrapper), never in storage or logs.

## 4. Datagrams

Every datagram of this feature is **exactly 96 bytes of uniformly random-looking data**: no header, no version, no type,
no length (a future version uses a new label, §10). Three kinds, told apart only by the key that opens them.

### 4.1 Beacon (multicast)

```
n     : 16 random bytes (crypto/rand, one per datagram, never reused)
slot  : 8 × 8 bytes; slot[i] = HMAC-SHA-256(K_tag_e(contact_i), 0x42 ‖ dir ‖ src_ip16 ‖ n)[0:8]   for 8 real contacts, or
        8 random bytes for a dummy slot (indistinguishable from a real one)
pad   : 16 random bytes
```

`src_ip16` is the 16-byte form of the beacon's **source IP** (IPv4 mapped): the tag is bound to the link address it was
sent from, so a recording replayed from another host or network does not match (§7.2). A beacon carries tags for up to **8 contacts** (slots are shuffled). A node with more contacts sends the set in
groups of 8: its *beacon set* (§4.5) is cut into groups and **every group is sent in every tick**, spread randomly over
the first second of the tick (≤ 8 datagrams per interface per family). With **no contact in the set nothing is sent and
no socket is opened**. There is **no address, port, name, node id, device id or version in a beacon**.

Sent to group `224.0.0.x:P` (IPv4, TTL 1) and `ff02::y` (IPv6, hop limit 1) with `IP_MULTICAST_LOOP` off. The values
`x`, `y`, `P` are **proposed, assigned by the TEO** (IPv4 group MUST be inside `224.0.0.0/24`, the link-local block that
routers never forward; `P` in the unassigned user range; §12 Q4). The beacon's **source port is a fresh ephemeral port, new for each epoch**, never the handshake listener port; the
listener answers to the observed `ip:port`, and the sender keeps that socket open for the epoch plus 60 s. A fixed or
per-boot port would fingerprint a device across address changes (§6.3).

### 4.2 Probe (unicast reply to a matched beacon)

```
n2   : 16 random bytes
tag  : HMAC-SHA-256(K_tag_e, 0x50 ‖ dir ‖ n2)[0:8]
ct   : ChaCha20-Poly1305(K_seal_e, nonce = n2[0:12], aad = 0x50 ‖ dir ‖ hs_S ‖ hs_R,
         plaintext = n(16) ‖ challenge(16) ‖ zero-pad to 56 bytes)   → 56 + 16 = 72 bytes ... total 16 + 8 + 72 = 96
```

(`dir`/`hs_S`/`hs_R` refer to the probe's sender and receiver; the `n` inside is the nonce of the beacon being
answered, so a probe is bound to one beacon; `n2` MUST be fresh random.) A probe is sent only if the beacon's source IP
passes the on-link test of §5.2 **on the receiving interface**, and after a random delay of 0–1 s (§6.3 R6).

### 4.3 Ack (unicast reply to a valid probe)

Same layout with prefix byte `0x41`; plaintext = `challenge(16) ‖ count(1) ‖ count × (suite u16 ‖ port u16) ‖ zero-pad`.
`count` ≤ 4: the local listener ports (suite per registries.md §6.1; v2 uses `noise3`). The listener's **IP is the source
address of the ack**, never a value inside a packet.

### 4.4 Sequence

```
A  --beacon (multicast)------------------>  B,C,...        B finds a slot it can open (§5.1)
A  <--probe (unicast to A's source ip:port)  B             proves B holds K_pair, echoes A's beacon nonce, adds challenge
A  --ack  (unicast to B's source ip:port)->  B             proves A holds K_pair, answers the challenge, gives ports
B/A  ordinary v2 handshake over ip:port from the ack       the lower device ID dials; the other dials after 5 s of silence
```

No datagram is larger than the one that caused it (96 B each way): **no amplification** (G3). An ack is sent only for a
probe that opens, whose `n` is one of the node's last 32 beacon nonces (≤ 60 s old), and whose challenge was not
answered before, and only to the exact `ip:port` a probe came from; an ack is opened only with the key set of the contact
the probe addressed. A beacon, probe or ack that fails any check is dropped **silently**: no error, no ICMP-visible
difference (AD20).

### 4.5 Who is beaconed, and per-contact switch

The *beacon set* and the *listener set* are the same set: the mutual contacts the user has not muted, the most recently
active first, at most **64** (8 datagrams per tick). Two contacts may rank each other differently and so miss each other
when both exceed 64 (§12 Q2). The user can **mute a contact** ("do not show that I am nearby"): its slot is never sent and its
beacons are not answered. Muting is local and silent for the contact. More than 64 contacts: the 64 most recently active
(§12 Q2).

## 5. Listener rules

### 5.1 Matching

Per received 96-byte datagram, after the rate gates of §7.3: for each contact in the listener set (§4.5) and each
`e' ∈ {e-1, e, e+1}` compute the expected slot tag with `dir(contact→self)`, the datagram's **source IP** and `n` (`K_tag_e` is cached per epoch); a match is an 8-byte equality with
any of the 8 slots (constant-time comparison). An `e` window of ±1 tolerates clock error of about ±2–4 minutes; a larger
error simply finds nothing (the UI says so, §9). A match yields **only a hint**: the node sends one probe, and nothing
more happens until a valid ack proves the sender (§4.4). A match never changes state by itself.

Replay cache: the nonces `n` of **matched** beacons only (never of every received datagram, so a flood cannot evict it),
last 4096, LRU, 64 KiB: a beacon whose `n` is cached is ignored. The cache is lost on restart; the tag's source-IP
binding and the 2-minute epoch bound the replay window to a few minutes anyway. Probe limiter: one probe in flight per
**(contact, source ip)**, at most 1 per 30 s per pair; **a valid ack resets it**; an unanswered probe never blocks a probe
to another source or to the real one.

### 5.2 Which address may be dialed

The listener dials `ack.source_ip : port` **only if** the IP is on the listener's own link — inside a directly
connected subnet of the interface that received the ack (IPv6: link-local with that interface's zone, or inside the
interface's on-link prefixes). Loopback, multicast, unspecified, off-link and any address that does not match the
receiving interface are never dialed. This is stricter than `punch.FilterTargets` (`punch/targets.go`), which forbids
LAN targets unless both ends share a NAT: here the address comes from a datagram **authenticated with `K_pair` and
received on the link**, not from a peer-supplied target list, so security.md S40 (V4: a peer must not steer datagrams at
something it did not announce) still holds. (A probe follows the same on-link test, so a spoofed off-link source gets nothing.) The dial is the unchanged handshake with the contact's stored card (suites,
masking keys, `hs_key`); only the *endpoint* is replaced (a `DialOpt` endpoint override, no wire change).

At most **one** port of an ack is tried until a handshake completes (the others only after it fails); at most one dial
per contact per 30 s **and one per source IP per 30 s across all contacts**. The first flight of a dial is the one the
handshake already defines (about 1.2 KB, handshake.md), so a malicious contact that spoofs an on-link victim's IP can
cause **one such flight per 30 s per victim**, not more (T11, residual).

## 6. What an observer sees

### 6.1 Passive observer on the link / any device on the link

Sees: 96-byte UDP datagrams to the proposed group and port, each uniformly random, at 5–35 s intervals (§7.1), from the
sender's link-layer and IP address; unicast 96-byte pairs between two hosts after a match.
Does **not** see: any account, node, device, name, version or contact count; any byte that repeats between two
datagrams (the nonce is fresh per datagram, so tags differ even inside one epoch — **stronger than "no linking between
epochs"**); which slot is real; the ports until the ack, and the ports are sealed anyway.
A **non-contact device** that runs the same code gets the same view: it opens nothing, because `K_pair` needs an hs
private key of one of the two parties; it only spends a bounded amount of CPU (§7.3).

### 6.2 A contact

A contact learns exactly what the feature is for: *this device is on my link now* (and its IP). A contact **cannot** tell
whether an unopenable slot belongs to someone else: it has no key for any other pair. Every contact therefore learns the
person's **physical presence on a network** — this is the feature, and the per-contact mute and the global switch
(§8) are its consent (§12 Q3).

### 6.3 Residual leaks (accepted, stated)

R1 the link operator and any host see the source IP/MAC: **tracking inside one link by link-layer address is not
prevented** (MAC randomization of the OS is the only defence); R2 the **port and group are a fingerprint** that this
software family runs on the host (a fixed port is unavoidable for a no-prior-state discovery); R3 the number of
datagrams per cycle is `ceil(min(contacts,64)/8)`, so a link observer learns the contact count to a granularity of 8
(§12 Q2); R4 timing: a host that only sends beacons while its user is at the machine shows activity; R6 **match traffic pattern**: a passive on-link observer without keys sees a multicast beacon, then 96-B unicasts between two
hosts, then a handshake: a directed contact edge between two *hosts*, and the number of responders per beacon (a finer
contact count than R3). Probes are delayed randomly (§4.2) but not hidden; no name or account is revealed, but host-level
linking over time is possible; R7 **wormhole**: an attacker can bridge beacon/probe/ack between two networks, so "nearby"
is **not proof of proximity** and MUST NOT be used for any trust decision; R5 an attacker who
holds `hs_private` of a device (disk compromise) can recognise that device's beacons for **past recorded** packets of
epochs it has keys for — this is the ordinary price of a key derived from a long-lived static key (§12 Q1).

## 7. Abuse: replay, forgery, amplification, flood

### 7.1 Rates (sender)

One beacon datagram per interface per tick, per IP family, so at most 2 per tick. Tick interval: uniform in
**[5 s, 15 s] for 60 s after start, network change or a window focus, then 30 s ± 20 %**; the groups are spread over one second (§4.1) (AD13), with random jitter on
every tick. At most **4 interfaces** (the first by metric). Interfaces that are down, loopback, point-to-point, TUN/VPN
(`tunmode`), or marked public by the OS (§8) get nothing. A beacon is never sent to a unicast address, never
forwarded, and never leaves the socket with TTL > 1.

### 7.2 Replay and forgery

| Attack | What it gets | Why it fails or is bounded |
|---|---|---|
| Record and replay a beacon (same host) | a second probe | nonce cache: ignored; at most 1 probe per contact per 30 s |
| Replay a recorded beacon on another network (contact oracle: who answers?) | nothing | tag bound to source IP and a 2-minute epoch; a probe goes only to an on-link source; residual only for a same-link attacker spoofing A's exact IP within ~6 min |
| Replay with an **off-link or victim IP as source** (reflection) | nothing off-link; on-link victim: one 96-B probe per matching contact, per beacon | probe only to on-link sources, ≤ beacon in size, 1 per (contact, source) per 30 s, no ack ⇒ nothing else |
| Forge a beacon for contact C | nothing | slot needs `K_tag` |
| Forge a probe/ack | nothing | AEAD under `K_seal_e`; ack needs the live challenge |
| Beacon-spoof from a **contact** that is malicious | one dial to a host on the same link, ≤ 1 per 30 s | the contact could dial it by itself; §5.2 forbids off-link; residual (T11) |
| Replay an old ack | nothing | challenge is single-use and bound to a recent beacon nonce |
| Man in the middle of the unicast pair | redirect the dial to its own address | the **handshake** authenticates the device; at worst a failed handshake (silent close) and a 30 s back-off |
| Preempt the real beacon by replaying it first | the real beacon (same `n`) is ignored once | the nonce is cached only after a match; limiter is per (contact, source) and reset by a valid ack; next beacon has a new `n` |

### 7.3 Listener limits (flood)

Order of gates, all before any crypto: (1) length ≠ 96 → drop; (2) interface not enabled → drop; (3) **per source** (IPv4
/32, IPv6 **/64**) **8 datagrams/s**, in an LRU map of 1024 sources with 60 s idle expiry (a full map evicts the oldest
idle entry, it never rejects a new source); (4) then the global bucket **128 datagrams/s, burst 32**. Then at most
`3 epochs × 64 contacts × ≤ 4 key sets` = 768 HMACs per datagram (`K_tag` cached per epoch; probes and acks pay the
same, acks only for the contact probed): worst case 128 × 768 ≈ 98 000 HMAC/s, about a tenth of one core. A single
flooder is stopped by (3) before it can starve the global bucket; a /64 or many-source flood can still use up the global
bucket and delay discovery **for its duration only** (stated residual). Memory: replay cache 64 KiB + source map ≈ 40 KiB + per-contact state (<1 KiB each),
**all fixed**: a 10 000 datagram/s flood neither raises memory nor starves the rest of the node. Probe and ack state
(≤ 32 live challenges, 60 s) are bounded the same way. Logs carry the class of a drop and a counter, **never** an IP, a
tag, a nonce or a contact (the `internal/v2/…` log rule); metrics have no per-contact or per-source labels.

## 8. Switch, modes and where it is off

Setting `network.lan_discovery` ∈ `auto` (default) | `on` | `off`, stored in the profile.

| Condition | Result |
|---|---|
| `network.anonymous = tor` or `relay`; visibility `anonymous` | **hard off**: no socket is opened, no group joined, no packet sent or read; the switch is shown locked with the reason |
| mode "strict" (kill switch / strict mode) | hard off, same |
| proxy mode (SOCKS5/Tor for own traffic) | off unless the user sets `on` (§12 Q5): a datagram that does not go through the proxy would contradict the promise |
| OS says the network is **public** (Windows `NetworkListManager` category, NetworkManager connectivity zone) | `auto` = off on that interface |
| OS says private/domain | `auto` = on |
| OS gives no network type (most Linux/macOS setups) | `auto` asks once on first use: "Find friends on this network?" and remembers per network name; no answer ⇒ off |
| user `off` | nothing opens |

Hidden/unlisted visibility does **not** disable it: only contacts can read it (§12 Q5). Turning the switch off or
entering a hard-off mode closes the socket and drops every in-memory key and cache at once. A mode change is evaluated
each tick; there is no state that survives it.

## 9. Product behaviour (what the UI may and may not claim)

- Contact row: a mark **"nearby"** while a valid ack arrived in the last 90 s; path text **"local network"** once a
  session runs over the local address. No mark is drawn from an unanswered match.
- Text when external reachability is gone (the app already knows): "Internet unavailable — only contacts nearby work."
  Never "works during blocks"; claims only as §11.
- Known limits, to be said in the help text: Wi-Fi client isolation and APs that drop multicast stop it; clocks that
  differ by over ~10 minutes find nothing (the UI says "check the clock"); a first-run OS firewall prompt (Windows) must
  be allowed for private networks.
- No notification of "contact X is nearby" by default (it would leak presence to anyone who sees the screen).

## 10. Compatibility and versioning

No card field, no capability bit (a bit would advertise the feature to everyone who reads the card). A node without the
feature neither joins the group nor opens the port: it sees nothing and is unaffected. A node with it facing such a
contact gets no answer and shows nothing. A **future** version uses new labels; old listeners simply never match (a
mismatch is silence). Nothing here changes handshake, frames, objects, DHT or services, so no CHANGES-from-v1 wire
entry is needed beyond the three labels. Not built for mobile/32-bit-excluded platforms: the package compiles with the
whole `internal/v2/...` matrix (android, ios, linux/arm, linux/386) and is a no-op where multicast is unsupported
(build tag; platforms.md).

## 11. Connection without the DHT, and the contact by QR

### 11.1 Without DHT

After a valid ack the ordinary v2 session opens over `ip:port` (§5.2). Nothing else is needed: the contact's card is
already stored (`CardBook`), the handshake needs no DHT lookup, no bootstrap, no relay and no DNS. Once the session
exists, chat, files, the local queue and `convsync` run as always; mailbox/relay are simply unreachable. Calls need a
direct path: the call module must not wait on STUN/DHT (implementation check R14).

### 11.2 Adding a contact when meeting (QR)

Reuse the existing **invitation link** (objects.md §10.3, `links.Invite` / `links.Redeem`), no new object:

1. Node A mints an invitation whose card lists its **local** listener endpoint(s) (private IPv4/IPv6 link-local) and one
   masking key, **one use, lifetime 15 minutes by default** (setting up to 24 h), flags `unlisted | invite-scoped`.
2. The UI shows it as a **QR** (the `echofog://join?…` text; the link format deflates the card: about 1.2–1.8 KB, one
   QR) and as text/file (`.echofog-link`) for machines without a camera.
3. Node B scans with a camera or opens the file → `links.Open` parses it **offline** (it needs no network); on user
   confirmation `links.Redeem` dials A's local endpoint with the access secret. No DHT is involved.
4. Both sides run the ordinary redemption: B receives a personal pass and A's peer card; both add the other as a mutual
   contact; from then on §4 finds them even if one changes IP.

Rules: the QR/link carries a secret and the inviter's private LAN address: it is shown only on an explicit user action,
is single-use, and is never logged (the existing `Invitation` redaction applies). A person who photographs the QR **and**
reaches the endpoint before the guest can redeem it — hence short lifetime, one use, and a visible "wait for a scan" UI
with a 6-digit check shown on **both** screens after the handshake (derived from the session transcript hash; both users
confirm they match) **(§12 Q6)**. The contact is **committed on both sides only after both confirm**; a decline, a
mismatch or a timeout (60 s) deletes the pending contact and its pass, and the secret **burns on the first handshake
attempt** whatever its outcome, so a photographer who redeems first is visible: the real guest sees a loud "invitation
already used" and no contact exists. A public-node contact link (no secret) is not used for this: its addresses are not local.

## 12. Questions to the owner / TEO (decisions that change wire meaning or privacy; not decided here)

| # | Question | Default taken in this draft |
|---|---|---|
| Q1 | Pair key from `hsA×hsB` (no new secret/message) vs a **separate random `lan_key`** exchanged once inside a session (new service message = wire change, revocable and unaffected by `hs_key` rotation) | `hsA×hsB`; accept R5 |
| Q2 | Contact-count leak of §6.3 R3: accept 8-granularity, or send a **fixed** 4 datagrams per cycle regardless (costs traffic, caps at 32 contacts) | accept; cap 64 |
| Q3 | Every mutual contact learns "I am on this LAN". Opt-in per contact instead of opt-out (mute)? | opt-out with mute |
| Q4 | Assign the multicast groups, the UDP port and the three labels (registries §7.5) | proposed in §3.1/§4.1 |
| Q5 | Default in proxy mode (off) and hidden visibility (on) | as in §8 |
| Q7 | Epoch of 2 min instead of the task's 10 min (limits the replay/oracle window; skew tolerance falls from ±10 to ±2–4 min, so offline machines with bad clocks find nothing) | 2 min |
| Q6 | Confirm-code step on the QR meeting (adds a user step; blocks a shoulder-surfing race) | included |

## 13. Threat table

| ID | Threat | Mitigation | Red test |
|---|---|---|---|
| T1 | Passive observer identifies sender/contact | random 96 B, no header, per-datagram nonce, dummy slots (§4.1, §6.1) | R3, R4 |
| T2 | Tracking across epochs, networks or within an epoch | no byte repeats between datagrams (§6.1); link-layer tracking is residual R1 | R3 |
| T3 | Non-contact matches/learns contacts | needs `K_pair` (§3.2) | R5 |
| T4 | Reflection/reply to a victim (amplification) | reply ≤ request (96 B); probe only to an on-link source; 1 probe/(contact,source)/30 s; matched-nonce cache; ack only for a live challenge (§4.4, §5.1, §7.2) | R8, R9 |
| T5 | Replay of beacon/probe/ack, incl. on another network (contact oracle) | source-IP-bound tag, 2-min epoch, nonce cache, single-use challenge | R7, R7b, R9 |
| T6 | Forged beacon/probe/ack | HMAC tag + AEAD (§4) | R6 |
| T7 | Flood DoS (CPU, memory) | gates before crypto, fixed memory (§7.3) | R10 |
| T8 | Redirect the dial off-link or to loopback/other host | on-link-only rule (§5.2) | R11 |
| T9 | Beacon leaks to the internet / other segments | TTL 1, hop limit 1, link-local groups, per-interface send, no TUN | R12 |
| T10 | Beacon in anonymous/strict/proxy mode | hard off, no socket (§8) | R13 |
| T11 | Malicious contact steers a dial flight (~1.2 KB per 96-B ack) at an on-link host | 1 port, ≤ 1 per source per 30 s, on-link only; accepted | R11 |
| T18 | Passive observer reads the match pattern (host-to-host unicast pairs); wormhole relay fakes "nearby" | stated residual R6/R7; no trust use of the mark | — |
| T19 | Port/source-port fingerprint across address changes | fresh ephemeral beacon port per epoch (§4.1) | R12 |
| T20 | Flood blocks discovery | per-source gate first, /64 keying, eviction (§7.3) | R10 |
| T21 | QR photographer redeems first | commit only after both confirm; secret burns at first attempt (§11.2) | R17 |
| T12 | `hs_key` rotation makes contacts mismatch offline | accept current and `prev_hs` for both sides (§3.2); a removed contact keeps a derivable key until rotation (documented gap, Q1) | R15 |
| T13 | Clock skew > ~10 min silently finds nothing | UI hint (§9), no fallback that weakens tags | R16 |
| T14 | QR/link intercepted | one use, 15 min, confirm code, redaction (§11.2) | R17 |
| T15 | Logs/metrics leak IPs, tags, contacts | class + counters only (§7.3) | R18 |
| T16 | Presence disclosure to contacts | mute per contact, global switch, no notifications (§4.5, §9) | R19 |
| T17 | Old/foreign node confusion | silence; no capability bit (§10) | R20 |

## 14. Mandatory red tests (for the code part; each as a failing commit first)

Package `internal/v2/lan` unless noted. Names are suggestions.

- **R1** `TestTwoNodesNoRouteChatAndFile`: two `node.Runtime` in separate network namespaces (Linux/WSL) or a
  loopback-segment simulator with **no route out**, DHT/bootstrap/relay unreachable: they find each other, exchange a
  chat message and a file of 5 MiB (the file is also run in the lab series, no testbed commit).
- **R2** `TestNoDHTDialPath`: the dial counters of DHT, bootstrap, relay and DNS are zero during R1.
- Statistical tests (R3, R4) use a **fixed seed** and a threshold of p < 10⁻⁹, so they are deterministic, not flaky.
- **R3** `TestBeaconNoStableBytes`: 1000 epochs × 8 beacons per contact set: no 8-byte window repeats between any two
  datagrams; per-byte chi-square over the corpus within bounds (uniform); same keys, different `n` ⇒ different packets.
- **R4** `TestBeaconLengthAndShapeConstant`: every datagram is 96 B for 0, 1, 8, 9, 64 contacts; a dummy slot cannot be
  told from a real one by any bit statistic.
- **R5** `TestNonContactNeverMatches`: a node with an hs key not in the pair, and a node with the right public keys but
  a wrong private key, match **zero** of 10⁵ datagrams of a real pair; a mutual-but-blocked or one-sided contact is not
  matched either.
- **R6** `TestForgedDatagramsDropped`: random, flipped-bit, wrong-epoch (±2), wrong-direction (reflected own beacon),
  wrong-length datagrams all dropped silently; reflected own beacon never creates a probe.
- **R7** `TestBeaconReplayOnce`: the same beacon twice ⇒ one probe; expired (±2 epochs) ⇒ none.
- **R7b** `TestReplayOnOtherLinkNoProbe`: a beacon recorded from source IP X and replayed from source IP Y, or from an
  off-link/spoofed source, produces **no probe**; the nonce cache is not filled by unmatched datagrams (10⁵ random
  datagrams leave a real replayed beacon still detected as a replay).
- **R8** `TestNoAmplification`: for any input stream, bytes sent ≤ bytes received per source (3 datagram kinds); an off-link
  spoofed source gets **zero** bytes; an on-link victim gets ≤ one 96-B probe per (contact, source) per 30 s.
- **R9** `TestAckNeedsLiveChallenge`: ack without a prior beacon nonce, replayed ack, ack after 60 s ⇒ no dial.
- **R10** `TestFloodBounded`: 10 000 datagrams/s for 20 s from 1, from 1000 spoofed sources and from one IPv6 /64 (a single source must not starve a legitimate pair at all; many sources may delay it only for their duration): CPU per second under the
  stated bound, `runtime.MemStats` flat (±1 MiB), legitimate pair still found after the flood; per-source map never
  exceeds its cap.
- **R11** `TestDialOnLinkOnly`: ack from loopback, multicast, unspecified, off-link IPv4/IPv6, wrong interface ⇒ no dial;
  >4 ports or >1 attempt/30 s ⇒ truncated.
- **R12** `TestMulticastTTL`: the beacon source port differs between epochs and is never the listener port; sockets use TTL/hop limit 1, loop off, send per allowed interface only, never on a TUN or
  non-enabled interface.
- **R13** `TestHardOffModes`: anonymous tor/relay, anonymous visibility, strict, proxy (default) ⇒ **zero sockets opened**
  (hook on the factory) and zero packets; switching into such a mode closes the sockets and wipes keys in the same tick.
- **R14** `TestCallOverLocalPathNoStun`: a call between the R1 nodes starts without STUN/DHT waits (manual 15 s recording
  stays the "Done" criterion).
- **R15** `TestPairKeyAcrossHsRotation`: contact rotates `hs_key`; during the `prev_hs` window both old and new match.
- **R16** `TestClockSkew`: ±9 min finds the peer, ±25 min finds nothing and sets a "check the clock" state.
- **R17** `TestQRInviteLocalRedeemOffline`: an attacker redeeming first with the photographed link leaves no committed contact on
  either side after the confirm step fails, and the secret is burnt; invitation minted with local endpoint redeems with no DHT; second use, expiry,
  wrong secret ⇒ refused with the uniform silent close; the link text is never logged.
- **R18** `TestNoIdentifiersInLogsOrMetrics`: capture slog and metrics during R1/R10: no IP, tag, nonce, hex of a key.
- **R19** `TestMuteContactNoSlotNoAnswer`.
- **R20** `TestOldNodeIgnores`: a node without the feature is unaffected; the feature node shows no "nearby" for it.
- Fuzz: `FuzzDatagram` (any bytes, length 0–2000, never panics, never allocates beyond the cap); 30 s per target.
- Mutations (self-check of the acceptor): remove the length gate, the nonce cache, the on-link check, the challenge
  check, the `dir` byte — each makes at least one test above red.

## 15. Size estimate (code part, class A)

| Part | Where | Production | Tests |
|---|---|---|---|
| keys, tags, packets, listener/sender state machine, limits | `internal/v2/lan` (new) | ~700 | ~900 |
| sockets per OS (multicast join, interface select, build tags, no-op fallback) | `lan/sock_*` | ~250 | ~150 |
| node integration: switch, modes, dial endpoint override, events | `node`, `app` | ~250 | ~300 |
| QR/invitation local endpoint, confirm code | `links`, `access` | ~150 | ~150 |
| UI: switch, "nearby" mark, QR show/scan, texts ru/en | desktop frontend | ~300 TS | ~100 |
| network-namespace/loopback-segment harness (R1, R10) | test-only | — | ~300 |

About 1.7k lines of production code and 1.9k of tests: **M**, 5–7 working days, one executor, one acceptor with the
security review (class A), full §4 and race on `lan`, `node`, `links`. The lab runs (R1/R10 on real segments) stay
local, as a patch under `lab-private`, not committed (`CLAUDE.md` item 9). Open implementation checks, not wire
questions: `links.Invite` for a visible (non-hidden) node; `DialOpt` endpoint override; call module offline waits;
Windows firewall prompt; `golang.org/x/net` multicast API on every build target.
