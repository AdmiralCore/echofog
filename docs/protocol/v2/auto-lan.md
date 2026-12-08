# Nearby contacts without the internet (auto-lan)

Status: **application-layer format, version 1, draft for review, revision 3** (AUTO-1, specification only; no code
exists). Two contacts on one local network (home, dorm, office, campus) find each other and talk **with the external
internet completely off**: no DHT, no bootstrap list, no relay, no DNS. The connection itself is the ordinary v2
handshake over a local address; this document adds only **how a node learns that a contact is on the same link, and at
which port**, and **how two people become contacts when they meet**.

It adds **no frame, no proto field, no card field, no service and no message of the session protocol**. It adds three
HKDF/HMAC labels (§3.1), one UDP port and one multicast group per IP family (§4.1): concrete values are fixed in this
document; the TEO records them in registries.md §7.5 (bookkeeping, no open question). A node without this feature is
unaffected (§10). Profile and event names: §8.1.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT, RECOMMENDED, MAY and OPTIONAL are to be interpreted as described in
RFC 2119 and RFC 8174 when, and only when, they appear in capitals.

## 1. Goals and non-goals

Goals: (G1) a contact is found on the link in at most ~35 s (the whole beacon set goes out in every tick, §4.1); (G2) a passive observer on the link, and a device that is
not a contact, learn **nothing in the content** that names a person, an account, a node or a version, and cannot link two
beacons by their bytes (§6; the on-link *traffic pattern* of a match is a stated residual, §6.3 R6); (G3) **a node never answers a datagram with a larger one** (a property of the node, not of the link: one beacon may be answered by many contacts, §7.2), probes at most ~4 times per 30 s per contact, and dials **only an address that has just returned a valid ack** and that is on its own link, one first flight per source per 30 s (§5.2, §7.2); (G4) the
whole feature is one switch and is **off** where anonymity is promised (§8); (G5) a node's work and memory under flood
are bounded (§7.3).

Non-goals: hiding from the link itself that *some* EchoFog-like UDP traffic exists (§6.3); working through Wi-Fi client
isolation or a segment that drops multicast (§9); iOS; on Android anything but IPv4 on a Wi-Fi network while the app is
on screen (§8.2); Bluetooth or any non-IP link (AUTO-4); marketing claims beyond §11.

## 2. Terms

| Term | Meaning |
|---|---|
| contact | an account that is **mutual**: this node has accepted it and it has accepted this node. This node takes it as accepted by the other side once it has a profile or a message of it; one added from this side alone is not looked for. Its **devices** (the entries of its `devices/2` list for which a handshake has completed, so that the `hs_key` is **bound**, objects.md §3.2) are what the pair keys and slots are made for (§4.5) |
| `hsA`, `hsB` | the 32-byte X25519 static handshake keys (`hs_key`, akey stripped of its tag) of the two devices |
| `K_pair` | the pair key of two devices (§3.2); known only to them |
| epoch `e` | `floor(unix_time / 600)`: 10 minutes; the node's `Clock()` (no outside correction is assumed). The replay window is bounded by the source-IP binding and the nonce cache (§7.2), not by a short epoch |
| sender / listener | the node that sends a datagram / the node that acts on it; **the listener is the judge** of every limit |
| link | one directly attached IP subnet (or IPv6 link) of one interface |

## 3. Keys

### 3.1 Labels (proposed)

| Label | Use |
|---|---|
| `echofog/autolan/pair` | HKDF info of the pair key |
| `echofog/autolan/tag` | HKDF info of the per-epoch tag key |
| `echofog/autolan/seal` | HKDF info of the per-epoch sealing key |
| `echofog/autolan/digits` | HKDF info of the 6-digit meeting check (§11.2) |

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
`prev_hs` keys and for its own current and previous key (at most 4 pair keys per device pair, listener side; the sender uses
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
sent from, so a recording replayed from another host or network does not match (§7.2). A beacon carries tags for up to **8 devices** (slots are shuffled). The *beacon set* (§4.5) is cut into groups of 8 and
**every group is sent in every tick**, spread over the first 1.2 s of the tick at random times at least 100 ms apart (so
**at most 8 datagrams per interface per family per tick**). With **no contact in the set nothing is sent and
no socket is opened**. There is **no address, port, name, node id, device id or version in a beacon**.

Sent to **`224.0.0.241`** (IPv4, TTL 1) and **`ff02::ec10`** (IPv6, hop limit 1), UDP destination port **`47813`**, with
`IP_MULTICAST_LOOP` off. The IPv4 group is inside `224.0.0.0/24`, the link-local block that routers never forward; the
TEO checks the three values against the IANA registries when recording them (a collision changes the number, not the
format). **The sender binds each beacon socket to one concrete interface address**: for IPv4 the interface's primary
address, for IPv6 its **link-local** address (never a temporary, ULA or global one: the OS must not choose). That
address is `src_ip16` of the tag; a datagram whose observed source differs from it is not matched. The beacon's **source port is a fresh ephemeral port, new for each epoch**, never the handshake listener port; the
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
passes the on-link test of §5.2 **on the receiving interface**, after a random delay of 0–1 s (§6.3 R6), and within the
probe budget of §5.1. A valid probe also marks the sender "nearby" (§9), as a valid ack does.

### 4.3 Ack (unicast reply to a valid probe)

Same layout with prefix byte `0x41`; plaintext = `challenge(16) ‖ count(1) ‖ count × (suite u16 ‖ port u16) ‖ zero-pad`.
`count` ≤ 4: the local listener ports (suite per registries.md §6.1; v2 uses `noise3`). The listener's **IP is the source
address of the ack**, never a value inside a packet, and an ack is accepted **only** from the exact `ip:port` the probe was
sent to, received on the interface the probe left from (§4.4).

### 4.4 Sequence

**Socket rule.** An ack leaves from **the same socket (source `ip:port`) the beacon was sent from**, and a probe is answered to the
observed source of the beacon; the node that probed accepts an ack only from that destination (below). Otherwise an honest
ack would be dropped by the very rule that stops a forged one.

```
A  --beacon (multicast)------------------>  B,C,...        B finds a slot it can open (§5.1)
A  <--probe (unicast to A's source ip:port)  B             proves B holds K_pair, echoes A's beacon nonce, adds challenge
A  --ack  (unicast to B's source ip:port)->  B             proves A holds K_pair, answers the challenge, gives ports
B/A  ordinary v2 handshake over ip:port from the ack       the lower device ID dials; the other dials after 5 s of silence
```

No datagram is larger than the one that caused it (96 B each way): a node never sends more bytes than it received for
the one datagram it answers (G3). An **ack is accepted only from the destination `ip:port` of the node's own probe**, on the
same interface; an ack from any other source is dropped silently, and the dial goes **only** to that address (§5.2). An ack is sent only for a
probe that opens, **at most one ack per beacon nonce `n` of this device and at most 4 acks per device per 30 s in total** (a probe
stream with one `n` and ever-new challenges gets one ack), whose `n` is one of the node's last 256 beacon nonces (≤ 60 s old; 8 groups on up to 4 interfaces and 2 families per tick need more than 32), and whose challenge was not
answered before, and only to the exact `ip:port` a probe came from; an ack is opened only with the key set of the contact
the probe addressed. A beacon, probe or ack that fails any check is dropped **silently**: no error, no ICMP-visible
difference (AD20).

### 4.5 Who is beaconed, and per-contact switch

The *beacon set* and the *listener set* are the same set: the **devices** of the mutual contacts the user has not muted,
the most recently active first, at most **64 devices** (8 datagrams per tick). A contact with k devices uses k places
(v2 ships one device per account; objects.md §3.4). **The user's own other devices are not part of this feature** in this
version (offline sync between one's own devices is a non-goal; a later version adds them under the same rules). Two
contacts may rank each other differently and so miss each other when both exceed 64 (accepted). The user can **mute a contact** ("do not show that I am nearby"): its slot is never sent and its
beacons are not answered. Muting is local and silent for the contact. More than 64 devices: the 64 most recently active.

## 5. Listener rules

### 5.1 Matching

Per received 96-byte datagram, after the rate gates of §7.3: for each contact in the listener set (§4.5) and each
`e' ∈ {e-1, e, e+1}` compute the expected slot tag with `dir(contact→self)`, the datagram's **source IP** and `n` (`K_tag_e` is cached per epoch); a match is an 8-byte equality with
any of the 8 slots (constant-time comparison). An `e` window of ±1 tolerates clock error of **10–20 minutes** (depending on where in the epoch the clocks sit); a larger
error simply finds nothing, and the node cannot tell this from "nobody nearby" (§9 says so in the help text). A match yields **only a hint**: the node sends one probe, and nothing
more happens until a valid ack proves the sender (§4.4). A match never changes state by itself.

Replay cache: the nonces `n` of **matched** beacons only (never of every received datagram, so a flood cannot evict it),
last 4096, LRU, 64 KiB: a beacon whose `n` is cached is ignored. The cache is lost on restart; the tag's source-IP
binding bounds a replay to a same-link attacker that also spoofs A's exact source IP (and the 30-minute window of three
epochs). **Probe budget:** one probe in flight per (device, source ip), at most 1 per 30 s per pair, and **at most 4 probes
per device per 30 s in total** (an honest device has 1–3 addresses); a valid ack resets the pair limiter, never the
total; an unanswered probe never blocks a probe to another source or to the real one (the real one is within the total).

### 5.2 Which address may be dialed

The listener dials `ack.source_ip : port` **only if** the ack came from the destination `ip:port` of its own probe (§4.4)
and the IP is on the listener's own link — inside a directly
connected subnet of the interface that received the ack (IPv6: link-local with that interface's zone, or inside the
interface's on-link prefixes). Loopback, multicast, unspecified, off-link and any address that does not match the
receiving interface are never dialed. This is stricter than `punch.FilterTargets` (`punch/targets.go`), which forbids
LAN targets unless both ends share a NAT: here the address comes from a datagram **authenticated with `K_pair` and
received on the link**, not from a peer-supplied target list, so security.md S40 (V4: a peer must not steer datagrams at
something it did not announce) still holds: a contact cannot steer a dial at a victim, because the dial goes to the address
that **answered** with a valid ack, and a victim cannot ack. (A probe follows the same on-link test, so a spoofed off-link source gets nothing.) The dial is the unchanged handshake with the contact's stored card (suites,
masking keys, `hs_key`); only the *endpoint* is replaced (a `DialOpt` endpoint override, no wire change).

At most **one** port of an ack is tried until a handshake completes (the others only after it fails); at most one dial
per contact per 30 s **and one per source IP per 30 s across all contacts**. The first flight of a dial (about 1.2 KB, handshake.md) is larger than the 96-B ack that
opened it; that is acceptable because it goes to the address that **proved `K_pair`** a moment ago, which only the
contact can do. A malicious contact can at most make a node send 96-B **probes** at an on-link victim (budget above), never
a dial flight (T11).

### 5.3 A node without a listener

A node whose cards name no listener (an ordinary client) can still be reached on a network its user marked:

- while the user has at least one marked network, its **peer** card (never the public or an invitation card, so never
  the DHT) carries `lan_mask`: the masking key of the LAN listener, with **no address and no port**. When the key
  appears or goes, the node SHOULD send the new card with CARD_UPDATE (feature `card-push`, objects.md §3.6) on its
  live sessions with contacts; a peer without the feature learns it with the next handshake;
- the listener is a `noise3` listener bound to the node's address **on a marked network only**; it opens when the node is
  on that network and closes when it leaves. Its port is chosen anew and travels only in the ack (§4.3);
- the address comes from discovery alone: the dialer takes the source of a valid ack, on its own link (§5.2), and the
  masking key from the contact's card;
- who is admitted does not change: the node answers as it does over a relay;
- with a relay-only route there is no `lan_mask`, no listener and no dial: the feature is hard off.

### 5.4 A session that already runs another way

While a contact device is nearby and the node's session with it sends over the internet or through a relay, the node
MUST bind one more path of that same session over the local address (PATH_BIND, wire.md §8.2; the stored card, only the
endpoint replaced, as in §5.2) and send on it once it is proven (wire.md §8.6). The earlier paths stay as standby ones.
Nothing new goes on the wire. The device with the higher ID leaves the dial to the other one for 5 s; retries back off
from 2 s to 30 s. When the local path fails, the session falls back to another of its paths (wire.md §8.3): the session,
its call and its stream are not broken; streams opened on the failed path are reset as on any path failure. Streams
already open on an earlier path stay there. None of this happens where the feature is off (§8), in particular with
"relay only" and in the anonymous mode, nor for a session without `path-migration`, nor under `low_power`. Choosing
"relay only" closes at once the local paths of the live sessions that have another path; the sessions go on over it. A
session that has no path but the local one is closed and dialed anew through a relay: a short break, and no direct way.
Under `low_power` (§8) paths that already live stay.

## 6. What an observer sees

### 6.1 Passive observer on the link / any device on the link

Sees: 96-byte UDP datagrams to the proposed group and port, each uniformly random, at 5–35 s intervals (§7.1), up to 8 per interface per tick, from the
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
(§8) are its consent.

### 6.3 Residual leaks (accepted, stated)

R1 the link operator and any host see the source IP/MAC: **tracking inside one link by link-layer address is not
prevented** (MAC randomization of the OS is the only defence); R2 the **port and group are a fingerprint** that this
software family runs on the host (a fixed port is unavoidable for a no-prior-state discovery); R3 the number of
datagrams per cycle is `ceil(min(contacts,64)/8)`, so a link observer learns the contact count to a granularity of 8
(accepted); R4 timing: a host that only sends beacons while its user is at the machine shows activity; R6 **match traffic pattern**: a passive on-link observer without keys sees a multicast beacon, then 96-B unicasts between two
hosts, then a handshake: a directed contact edge between two *hosts*, and the number of responders per beacon (a finer
contact count than R3). Probes are delayed randomly (§4.2) but not hidden; no name or account is revealed, but host-level
linking over time is possible; R7 **wormhole**: an attacker can bridge beacon/probe/ack between two networks, so "nearby"
is **not proof of proximity** and MUST NOT be used for any trust decision; R5 an attacker who
holds `hs_private` of a device (disk compromise) can recognise that device's beacons for **past recorded** packets of
epochs it has keys for — this is the ordinary price of a key derived from a long-lived static key (§12 Q1).

## 7. Abuse: replay, forgery, amplification, flood

### 7.1 Rates (sender)

Per tick, per interface and IP family: one datagram per group of 8 devices, so **at most 8 per interface per family**,
spaced as in §4.1; with the interface cap below at most 64 per tick. Tick interval: uniform in
**[5 s, 15 s] for 60 s after start, network change or a window focus, then 30 s ± 20 %** (AD13), with random jitter on
every tick. At most **4 interfaces** (the first by metric). Interfaces that are down, loopback, point-to-point, TUN/VPN
(`tunmode`), **virtual adapters** (Docker/`docker0`/`veth`/bridge, Hyper-V `vEthernet`, WSL, VMware/VirtualBox host-only), or marked public by the OS (§8) get nothing. A beacon is never sent to a unicast address, never
forwarded, and never leaves the socket with TTL > 1.

### 7.2 Replay and forgery

| Attack | What it gets | Why it fails or is bounded |
|---|---|---|
| Record and replay a beacon (same host) | a second probe | nonce cache: ignored; at most 1 probe per (device, source) per 30 s |
| Replay a recorded beacon on another network (contact oracle: who answers?) | nothing | tag bound to source IP and epoch; a probe goes only to an on-link source; residual only for a same-link attacker spoofing A's exact source IP within the ~30-minute window |
| Replay with an **off-link or victim IP as source** (reflection) | nothing off-link; on-link victim: one 96-B probe per matching contact, per beacon | probe only to on-link sources, ≤ beacon in size, 1 per (contact, source) per 30 s, no ack ⇒ nothing else |
| Forge a beacon for contact C | nothing | slot needs `K_tag` |
| Forge a probe/ack | nothing | AEAD under `K_seal_e`; ack needs the live challenge |
| Beacon-spoof from a **malicious contact** (valid tag for the victim's source IP) | ≤ 4 probes (96 B each) per 30 s to an on-link victim, from this node; **no dial**, because the victim cannot ack | probe budget per device (§5.1); ack only from the probed address (§4.4) |
| Ack forged from the victim's address by the contact that received the probe | nothing | an ack is accepted only from the probe's destination `ip:port`; the real contact's address ≠ the victim's |
| Replay an old ack | nothing | challenge is single-use and bound to a recent beacon nonce |
| Man in the middle of the unicast pair | redirect the dial to its own address | the **handshake** authenticates the device; at worst a failed handshake (silent close) and a 30 s back-off |
| One beacon heard by N contacts, all probe one source | N × 96 B at that source | a property of multicast, **not** of the node's reply rule: each node sends ≤ its input; per-device budget and the 0–1 s delay spread it; bounded by the contacts of the beacon's owner |
| Preempt the real beacon by replaying it first | the real beacon (same `n`) is ignored once | the nonce is cached only after a match; limiter is per (contact, source) and reset by a valid ack; next beacon has a new `n` |

### 7.3 Listener limits (flood)

Order of gates, all before any crypto: (1) length ≠ 96 → drop; (2) interface not enabled → drop; (3) **per source address** (IPv4 /32, IPv6 **/128**) **16 datagrams/s sustained, burst 8** (one honest sender emits ≤ 8 per tick),
in an LRU map of 1024 sources with 60 s idle expiry (a full map evicts the oldest idle entry, it never rejects a new
source); (3b) for IPv6 an **aggregate cap per /64 of 64 datagrams/s** (the whole link is normally one /64, so the aggregate is
what stops one neighbour with many spoofed /128 addresses from using the whole global bucket for itself); (3c) a
**reserved budget of 32 datagrams/s for the 256 sources that matched a beacon in the last 10 minutes**, taken before (3b),
so known peers survive a flood; (4) then the global bucket **128 datagrams/s, burst 32** for the rest. Then at most
`3 epochs × 64 contacts × ≤ 4 key sets` = 768 HMACs per datagram (`K_tag` cached per epoch; probes and acks pay the
same, acks only for the contact probed): worst case 128 × 768 ≈ 98 000 HMAC/s, about a tenth of one core. A single
flooder is stopped by (3) and cannot starve anyone **else** (a host on the link that spoofs a victim's source address spends the
victim's /128 counter and silences exactly that victim's beacons: a link jammer, listed as a residual); a neighbour that **spoofs many source addresses on the same link**
can use up (3b)/(4) and delay the **first** discovery of a new pair **for the flood's duration only**; peers that matched
in the last 10 minutes keep their reserve (3c) (stated residual). Capacity: a campus link with 450 hosts that each send a
full 8-group set every 30 s offers ≈ 120 datagrams/s (the global bucket's size); with the usual 1–2 groups per host the
same bucket carries about 2000 hosts. Above that the excess is dropped and discovery only slows down. Memory: replay cache 64 KiB + source map ≈ 40 KiB + per-contact state (<1 KiB each),
**all fixed**: a 10 000 datagram/s flood neither raises memory nor starves the rest of the node. Probe and ack state
(≤ 32 live challenges, 60 s) are bounded the same way. Logs carry the class of a drop and a counter, **never** an IP, a
tag, a nonce or a contact (the `internal/v2/…` log rule); metrics have no per-contact or per-source labels.

## 8. Switch, modes and where it is off

Setting `network.lan_discovery` ∈ `auto` (default) | `on` | `off`, stored in the profile.

| Condition | Result |
|---|---|
| `network.anonymous = tor` or `relay`; visibility `anonymous` | **hard off**: no socket is opened, no group joined, no packet sent or read; the switch is shown locked with the reason |
| mode "strict" (kill switch / strict mode) | hard off, same |
| proxy mode (SOCKS5/Tor for own traffic) | off unless the user sets `on` (a datagram that does not go through the proxy would contradict the promise) |
| **`auto`** (the default) | nothing is sent or read, except on a network the user **marked as their own** (the switch "look for devices on this network"); what the OS calls private is not enough |
| OS says the network is **public** (Windows `NetworkListManager` category, NetworkManager connectivity zone) | `auto` = off where the OS is asked. The computer does not ask: Windows often calls a home Wi-Fi public, so the user's mark alone decides |
| `low_power` (a phone saving its battery) | no beacon, no listener, no new local dial; paths that already live stay. It counts from the moment the phone switches power saving on or off |
| a **full-tunnel VPN / TUN** (`tunmode`) is up | `auto` = off (presence on the LAN while the user chose a tunnel is not wanted); `on` keeps it, bound to the real interface only |
| the UDP port cannot be bound, the group cannot be joined, or the OS refuses multicast | **silent degradation**: the feature stays off for that interface, the switch shows "unavailable on this network", nothing else is affected |
| a network is identified by a hash of the **hardware address of its default gateway**, never by its name | where it cannot be read (no default route, macOS, iOS) the network cannot be marked and `auto` is off; the profile keeps the last 32 marks, no name or address in a log |
| **Android** (no gateway address to read, and the network name needs the location permission) | the identifier is a hash of the IPv4 gateway, prefix length, DNS servers, search domains and the IPv6 link-local gateway. When that gateway is built from a hardware address (`…ff:fe…`) the mark is kept; otherwise the connection's handle goes into the hash and the mark is held in memory only, until the network is left. A captive-portal network is public |
| user `off` | nothing opens |

Hidden/unlisted visibility does **not** disable it: only contacts can read it. Turning the switch off or
entering a hard-off mode closes the socket and drops every in-memory key and cache at once. A mode change is evaluated
each tick; there is no state that survives it.

### 8.1 Names (additive)

- Profile field **`network.lan_discovery`**: `auto` | `on` | `off`; **absent in an old profile = `auto`**; unknown value = `off`.
- Per-contact **`lan_mute`** (bool, in the contact record; absent = false).
- Events (names, in the `node` event stream): **`lan.nearby`** `{contact, device, on: bool}` (on a valid ack or probe; off after
  90 s without), **`lan.path`** `{contact, local: bool}` when a session over the local address starts or ends, and
  **`lan.state`** `{state: on|off|locked|unavailable, reason}`. No event carries an IP, a port, a tag or a nonce.
- The status call returns the same state; nothing here changes an existing field, so older UIs ignore it.

### 8.2 Android

Only on a Wi-Fi network, IPv4, and only while a window of the app is on screen; the host's own hotspot and the
background are not covered. A Wi-Fi network without internet is not the system's default one, so every socket
of the feature (beacons, the listener of §5.3, the dials of §5.2 and §5.4) is bound to the Wi-Fi network
(`Network.bindSocket`). The multicast lock is held only while such a socket exists. Permissions:
`ACCESS_WIFI_STATE` and `CHANGE_WIFI_MULTICAST_STATE`, neither asked of the user.

## 9. Product behaviour (what the UI may and may not claim)

- Contact row: a mark **"nearby"** while a valid ack **or probe** arrived in the last 90 s; path text **"local network"** once a
  session runs over the local address. No mark is drawn from an unanswered match.
- Text when external reachability is gone (the app already knows): "Internet unavailable — only contacts nearby work."
  Never "works during blocks"; claims only as §11.
- Known limits, to be said in the help text: Wi-Fi client isolation and APs that drop multicast stop it; clocks that
  differ by over 10–20 minutes find nothing, and the node **cannot tell that from "nobody nearby"**, so the help text says "if a
  contact is next to you and not found, check the date and time on both devices" (a machine that dual-boots Windows and
  Linux often has a clock hours off); no "clock error" state exists; a first-run OS firewall prompt (Windows) must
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

Reuse the existing **invitation link** (objects.md §10.3, `links.Invite` / `links.Redeem`), no new object and **no new
message** (the confirmation below is local to each side, §11.2 rules):

1. Node A mints an invitation whose card lists its **local** listener endpoint(s) (private IPv4/IPv6 link-local) and one
   masking key, **one use, lifetime 15 minutes by default** (setting up to 24 h), flags `unlisted | invite-scoped`.
2. The UI shows it as a **QR** (the `echofog://join?…` text; the link format deflates the card: about 1.2–1.8 KB) **only
   if the text is ≤ 1500 bytes** (a QR of that size is readable from a screen by a laptop camera; version 40 would carry
   2953 bytes but is not reliably readable), and **always** as text and file (`.echofog-link`), which is the fallback for
   larger links and for machines without a camera. Code check: measure a real card.
3. Node B scans with a camera or opens the file → `links.Open` parses it **offline** (it needs no network); on user
   confirmation `links.Redeem` dials A's local endpoint with the access secret. No DHT is involved.
4. Both sides run the ordinary redemption: B receives a personal pass and A's peer card. Each side then shows a 6-digit
   check (§ rules below) and adds the other as a mutual contact **only when its own user confirms**; from then on §4 finds
   them even if one changes IP.

Rules: the QR/link carries a secret and the inviter's private LAN address: it is shown only on an explicit user action,
is single-use, and is never logged (the existing `Invitation` redaction applies). A person who photographs the QR **and**
reaches the endpoint before the guest can redeem it — hence short lifetime, one use, and a visible "wait for a scan" UI
with a 6-digit check shown on **both** screens after the handshake (derived from the session's channel-binding hash both
ends already hold; the users compare the digits aloud). **No message carries the confirmation**: each side keeps the
other as a *pending* contact (not mutual, not in any beacon set, §4.5) and turns it into a contact only when its own user
presses "match"; a decline, a mismatch or a timeout (60 s) deletes the pending contact locally, **and on the inviter's side revokes the
personal pass that the redemption issued (the pass record is deleted)**, so a photographer who redeemed first with a valid secret
keeps no access after the inviter says "no". If one side declines, the
other keeps a one-sided entry that never matches (mutual needs both) and that its user can delete. The secret **burns at
the first handshake that presents it** (a valid `pass_id` with the correct access proof), whatever the user decides;
malformed or wrong-secret packets do not burn it, so a stranger cannot cancel an invitation by sending garbage. A
photographer who redeems first therefore wins at most a pending contact that the real guest sees as "invitation already
used" and that fails the digit comparison with the inviter. Implementation check: `links.Redeem`/`access` add the contact
immediately today and must gain the pending state (local, no wire change). A public-node contact link (no secret) is not used for this: its addresses are not local.

## 12. Question for the TEO (one line)

**Q1.** Confirm that the pair key is `X25519(hs_own, hs_peer)` (no new secret, no new message) and that its price is
accepted: a holder of an `hs_private` can recognise that device's **recorded** beacons of past epochs (R5), a removed
contact keeps a derivable key until the next `hs_key` rotation, and there is no forward secrecy. The alternative, a random
`lan_key` handed over inside a session, needs a new service message (a wire change) and is not specified here.

Closed in this revision (no owner decision needed): contact count to a granularity of 8 and a cap of 64 devices; opt-out
with per-contact mute; proxy mode off and hidden visibility on, `auto` as E25 item 5; epoch 10 minutes as in the task;
group/port/label values (§3.1, §4.1; the TEO only records them); the QR confirmation needs **no new message** (§11.2).

## 13. Threat table

| ID | Threat | Mitigation | Red test |
|---|---|---|---|
| T1 | Passive observer identifies sender/contact | random 96 B, no header, per-datagram nonce, dummy slots (§4.1, §6.1) | R3, R4 |
| T2 | Tracking across epochs, networks or within an epoch | no byte repeats between datagrams (§6.1); link-layer tracking is residual R1 | R3 |
| T3 | Non-contact matches/learns contacts | needs `K_pair` (§3.2) | R5 |
| T4 | Reflection/reply to a victim (amplification) | reply ≤ request (96 B) per node; probe only to an on-link source; ≤ 4 probes/device/30 s; matched-nonce cache; ack only from the probed address and for a live challenge (§4.4, §5.1, §7.2) | R8, R9, R9b, R21 |
| T5 | Replay of beacon/probe/ack, incl. on another network (contact oracle) | source-IP-bound tag, nonce cache, single-use challenge | R7, R7b, R9 |
| T6 | Forged beacon/probe/ack | HMAC tag + AEAD (§4) | R6 |
| T7 | Flood DoS (CPU, memory) | gates before crypto, fixed memory (§7.3) | R10 |
| T8 | Redirect the dial off-link or to loopback/other host | on-link-only rule (§5.2) | R11 |
| T9 | Beacon leaks to the internet / other segments | TTL 1, hop limit 1, link-local groups, per-interface send, no TUN | R12 |
| T10 | Beacon in anonymous/strict/proxy mode | hard off, no socket (§8) | R13 |
| T11 | Malicious contact steers a dial flight (~1.2 KB) at an on-link victim | ack accepted only from the probed address, dial only there; the victim cannot ack; only ≤ 4 probes/30 s reach it | R9b, R11, R21 |
| T18 | Passive observer reads the match pattern (host-to-host unicast pairs); wormhole relay fakes "nearby" | stated residual R6/R7; no trust use of the mark | — |
| T19 | Port/source-port fingerprint across address changes | fresh ephemeral beacon port per epoch (§4.1) | R12 |
| T20 | Flood (one neighbour, or spoofed sources in the link's /64) blocks discovery | per-/128 gate, /64 aggregate, reserve for recently matched peers, eviction (§7.3) | R10, R10b |
| T21 | QR photographer redeems first; garbage cancels an invitation | pending contact until own user confirms digits; burn only on a valid presented secret (§11.2) | R17 |
| T12 | `hs_key` rotation makes contacts mismatch offline | accept current and `prev_hs` for both sides (§3.2); a removed contact keeps a derivable key until rotation (documented gap, Q1) | R15 |
| T13 | Clock skew > 10–20 min silently finds nothing | help text only (§9); no fallback that weakens tags, no skew state | R16 |
| T14 | QR/link intercepted | one use, 15 min, confirm digits, redaction (§11.2) | R17 |
| T15 | Logs/metrics leak IPs, tags, contacts | class + counters only (§7.3) | R18 |
| T16 | Presence disclosure to contacts | mute per contact, global switch, no notifications, `auto` off under a full-tunnel VPN (§4.5, §8, §9) | R19 |
| T22 | Contact with several devices / own devices | slots per device, cap 64 devices, own devices out of scope (§4.5) | R22 |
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
- **R6** `TestForgedDatagramsDropped`: random, flipped-bit, wrong-epoch (±2), wrong source IP (tag made for another source), wrong-direction (reflected own beacon),
  wrong-length datagrams all dropped silently; reflected own beacon never creates a probe.
- **R7** `TestBeaconReplayOnce`: the same beacon twice ⇒ one probe; older than the 3-epoch window ⇒ none.
- **R7b** `TestReplayOnOtherLinkNoProbe`: a beacon recorded from source IP X and replayed from source IP Y, or from an
  off-link/spoofed source, produces **no probe**; the nonce cache is not filled by unmatched datagrams (10⁵ random
  datagrams leave a real replayed beacon still detected as a replay).
- **R8** `TestNoAmplification`: for any input stream, bytes sent ≤ bytes received per source (3 datagram kinds); an off-link
  spoofed source gets **zero** bytes; an on-link victim gets ≤ one 96-B probe per (contact, source) per 30 s.
- **R9** `TestAckNeedsLiveChallenge`: ack without a prior beacon nonce, replayed ack, ack after 60 s ⇒ no dial.
- **R24** `TestAckBudget`: a probe stream with one beacon `n` and different challenges gets ≤ 1 ack; any stream gets ≤ 4 acks per device per 30 s.
- **R25** `TestDeclineRevokesPass`: decline, timeout and digit mismatch revoke the pass the redemption issued; the pass is invalid
  afterwards, a photographer with a valid secret keeps no access.
- **R26** `TestAckFromBeaconSocket`: an ack from the beacon socket is accepted; from another port of the same host, no.
- **R27** `TestProfileFieldDefaults`: `network.lan_discovery` absent ⇒ `auto`, unknown ⇒ `off`.
- **R28** `TestEventsCarryNoIdentifiers`: `lan.*` events hold no IP, port, tag or nonce.
- **R29** `TestPortBusyDegradesSilently`: the port is taken ⇒ feature off for that interface, rest of the node intact.
- **R30** `TestDualStackLinkLocalTag`: with several IPv6 addresses on the interface the tag matches on the link-local one.
- **R9b** `TestAckOnlyFromProbedAddress`: a valid ack (right `K_pair`) from any `ip:port` other than the probe's destination, or
  on another interface, ⇒ no dial and no state change; a malicious contact that received the probe and acks "as the victim"
  never makes the node dial or send anything to the victim.
- **R10** `TestFloodBounded`: 10 000 datagrams/s for 20 s from 1 source, from 1000 spoofed sources: CPU per second under the
  stated bound, `runtime.MemStats` flat (±1 MiB), legitimate pair still found after the flood; per-source map never
  exceeds its cap.
- **R10b** `TestIPv6SameSlash64`: a neighbour in the **same /64** as an honest pair sends 16 datagrams/s: the pair is still
  found at once; 1000 spoofed /128 sources in the same /64 may delay a **new** pair only while the flood lasts, while a pair
  that matched in the last 10 minutes is still served from the reserve; the per-/128 and /64 counters never exceed their caps.
  Also: the full-campus load of §7.3 (450 hosts × 8 groups on one interface and one family, about 120 datagrams/s, against the global bucket) is
  replayed and the stated drop behaviour is checked.
- **R11** `TestDialOnLinkOnly`: ack from loopback, multicast, unspecified, off-link IPv4/IPv6, wrong interface ⇒ no dial;
  >1 port tried before the first fails, or >1 attempt per contact or per source per 30 s ⇒ truncated.
- **R12** `TestMulticastTTL`: the socket is bound to one interface address (IPv6: link-local; the tag matches with several IPv6
  addresses present, including a temporary one); the beacon source port differs between epochs and is never the listener port; sockets use TTL/hop limit 1, loop off, send per allowed interface only, never on a TUN or
  non-enabled interface.
- **R13** `TestHardOffModes`: anonymous tor/relay, anonymous visibility, strict, proxy (default) ⇒ **zero sockets opened**
  (hook on the factory) and zero packets; switching into such a mode closes the sockets and wipes keys in the same tick.
- **R14** `TestCallOverLocalPathNoStun`: a call between the R1 nodes starts without STUN/DHT waits (manual 15 s recording
  stays the "Done" criterion).
- **R15** `TestPairKeyAcrossHsRotation`: contact rotates `hs_key`; during the `prev_hs` window both old and new match.
- **R16** `TestClockSkew`: clocks apart by 9 min find each other at any phase of the epoch; apart by 21 min find nothing
  at any phase (no state, no error).
- **R17** `TestQRInviteLocalRedeemOffline`: an attacker redeeming first with the photographed link leaves only a pending contact
  that is deleted when the digits do not match (no contact is committed without the local confirmation), and the secret is
  burnt by the first valid presentation but not by garbage; invitation minted with local endpoint redeems with no DHT; second use, expiry,
  wrong secret ⇒ refused with the uniform silent close; the link text is never logged.
- **R18** `TestNoIdentifiersInLogsOrMetrics`: capture slog and metrics during R1/R10: no IP, tag, nonce, hex of a key.
- **R19** `TestMuteContactNoSlotNoAnswer`; the live switch is turned off in the middle of a tick: sockets closed, keys wiped.
- **R21** `TestProbeBudget`: a stream of beacons with valid tags for many spoofed on-link sources makes the node send ≤ 4
  probes per device per 30 s in total; a valid ack does not raise the total.
- **R22** `TestContactWithSeveralDevices`: k devices use k slots/keys and count against the 64; a removed device
  stops matching; own devices of the user are not beaconed.
- **R23** `TestVectors`: `vectors/auto-lan.json` (§16) matches the code and a second implementation; garbage packets do not
  burn an invitation; unbindable port or refused multicast ⇒ feature off, rest of the node unaffected; virtual adapters
  are not among the interfaces.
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

About 1.8k lines of production code and 2.1k of tests (the vectors and the pending-contact state included): **M**, 5–7 working days, one executor, one acceptor with the
security review (class A), full §4 and race on `lan`, `node`, `links`. The lab runs (R1/R10 on real segments) stay
local, as a patch under `lab-private`, not committed (`CLAUDE.md` item 9). Open implementation checks, not wire
questions: `links.Invite` for a visible (non-hidden) node; `DialOpt` endpoint override; call module offline waits;
Windows firewall prompt; `golang.org/x/net` multicast API on every build target.

## 16. Test vectors (required before the code)

`vectors/auto-lan.json`, produced by the generator `vectors/gen` and cross-checked by a second, independent implementation
(`vectors/crosscheck`), is the first commit of the code task (a format with HMAC over offsets needs it; it is the first
red test, R23). Inputs derive from `SHA-256("echofog v2 test vector seed: auto-lan/" ‖ name)` like the other vectors.
Required cases: two hs key pairs → `dh`, `K_pair`, `K_tag_e`, `K_seal_e` for an epoch (and for `e-1`, `e+1`); the `dir` byte
both ways; one beacon with 3 real slots and 5 dummy slots at a given `n` and `src_ip16` (IPv4-mapped and IPv6
link-local), listing the slot bytes; one probe and one ack at a given `n2`, challenge and ports with the full 96 bytes;
negative cases: wrong epoch, wrong source IP, wrong direction, flipped tag bit, wrong length (all must be rejected). The
byte values are **not** in this revision: they come from the generator, not from hand calculation.
