# Media over the relay as datagrams (STREAM-RELAY-DG-1)

**Draft — awaiting the architect's decision (черновик до решения архитектора).** Nothing here is normative. Builds on
[services.md](../services.md) §6.2, [wire.md](../wire.md) §8.4, and §10 of the direct-paths draft (`DGRAM_ATTACH`).

## 1. What is there and what is not (read in the code of `v2-int-1`)
- **R side is done.** `relay/server.go` serves mode 2: `HandleDatagram` forwards `RELAY_DGRAM` between the two sessions of a circuit
  only if the sender is an end of it, accounts bytes against `PerCircuit` and the rate (`account`), drops with counters
  (`DgramNoCircuit`, `DgramNotEnd`, `DgramOverLimit`, `DgramSendFailed`).
- **Client library is done.** `relay.DialDatagram`, `Hub`, `DatagramCircuit`, `Circuit.AttachDatagrams` (routes `SendDatagram` of a
  stream circuit over a datagram circuit).
- **Nobody uses it.** `node` never creates a `Hub`, never routes `RELAY_DGRAM` received on a session with a relay to a hub, never calls
  `DialDatagram`, and refuses mode 2 on INCOMING (`node/relay_client.go`, `in.Mode == relay.ModeDatagram` → false).
- **Gaps in the library:** `Circuit.ReceiveDatagram` reads the datagram circuit only once attached (a peer that fell back to the
  stream is not heard); `Circuit.OfferMedia` offers to the stream's carrier, not to the session with R; no age bound or layer order on
  the datagram side; the stream side has an age bound of 200 ms (`datagramMaxAge`) but drops oldest first, whatever the layer.

## 2. Why a wire field is needed (class A)
A `SEALED` datagram is sealed with the **path ID** in its AAD (`OpenDatagram(.., p.id)`). A node that holds several relay paths to
one peer (REACH keeps two circuits per pair) must therefore hand a received datagram to the path it was sealed for. Nothing on the wire
says which stream circuit a datagram circuit belongs to: INCOMING carries the rendezvous ID and the source, which two circuits of one
pair share. Pairing by "the newest" mis-pairs, and a mis-paired datagram fails to open and is dropped: the media is lost without a sign.

## 3. Proposal
- **Feature `0x0016 relay-datagram`** and **frame `0x0f DGRAM_ATTACH`** on the control stream (stream 0) of the session:
  `{ uint64 path_id = 1; uint64 cid = 2; uint32 max_payload = 3; }`, at most 32 bytes. `path_id` is a live relay path of this session;
  `cid` the circuit R drew for the datagram circuit. Both IDs are free in [registries.md](registries.md).
- **Opening (A, the end that dialed the path).** For a relay path P with `relay-datagram` negotiated and a session with R that
  carries datagrams (QUIC, not a byte carrier), A asks R for a mode-2 circuit with the rendezvous ID and `expect` of P, and sends
  `DGRAM_ATTACH{P, cid}` to B.
- **Answering (B).** B accepts an INCOMING of mode 2 only on a rendezvous ID it would answer for a stream circuit; the circuit stays
  unattached for at most 5 s. On `DGRAM_ATTACH` from the authenticated peer naming a `cid` it accepted from the relay of path `path_id`,
  B attaches it to that path and answers with its own `DGRAM_ATTACH{path_id, cid}`. A frame for another `cid`, relay or session changes
  nothing: the frame never moves a circuit between sessions.
- **Sending/receiving.** A side sends on the datagram circuit only after it holds the other's frame; it accepts datagrams from it as soon
  as it attached. A path reads datagrams from the datagram circuit **and** from the stream circuit at the same time (also what was already
  waiting at the attach). When the datagram circuit dies, it is detached, sending goes back to the stream circuit, the path lives on.
- **`max_payload`** is the largest `RELAY_DGRAM` payload the sender's session with R takes; the media room is the smaller of the two
  less the circuit ID (≤ 9) and the type byte. `0`: the leg is a byte stream, nothing to gain, the circuit is closed.
- **Fallback.** The stream circuit stays: the only path where UDP is closed (TLS/TCP carriers), and the way back.

## 4. Behaviour without wire changes
- **mediaFloor.** A datagram circuit travels on the QUIC session with R, so what the media layer offers (`OfferMedia`) goes to that
  carrier when a datagram circuit is attached (`Circuit.OfferMedia`). At R, the rate R forwards on `RELAY_DGRAM` is offered to the
  carrier of the receiving session, which stops the QUIC window from eating the rate after a loss.
- **Age.** Datagrams of a path queue at the sender for at most 250 ms; older ones are dropped. The call layer tells the class of a
  datagram (audio, base layer, upper layers) with a hint to `SendDatagramVia` (no wire field); on overload the oldest of the highest
  layer goes first, audio and the base layer last. The same bound and order apply to the stream circuit, replacing "oldest first".

## 5. Limits and abuse (security-review list)
R: datagram circuits are counted apart from stream circuits (1 per pair, 16 per session), still within 32 per IP and 200 in all; a
circuit not attached by its ends within 5 s is closed; 50 Mbit/s per peer, 4 GiB per circuit and 16 GiB per day stay; datagrams over the
rate are dropped, not queued. To check in the code: `account` for datagrams (per-sender bucket vs per-circuit), the cost of a forged
`cid` (no state), amplification (1:1, never answered), reflection (only between the two ends), memory of an unattached circuit, the
anchor stream's reset, `Hub` queue bounds (`dgramQueue = 256`, drops counted) and per-node limit of hub circuits.

## 6. How the claim is tested
- `memcarrier` applies loss to datagrams only, never to streams: a reliable circuit over it shows no loss effect, so an in-process
  relay test cannot be red for "1 % loss gives > 1 s". Real figures need a transport that retransmits: quic-go over a lossy, delayed
  in-memory UDP network (RTT 100 ms, 1 %, 4 Mbit/s): stream p95 delay against datagrams, as a characterization test in `mux`/`quicx`;
  functional tests in `node` (pairing, fallback, floor, age order); the cell of STREAM-RELAY-STAND-1 gives the real numbers.

## 7. Decisions for the architect
1. Class A: `DGRAM_ATTACH` and `relay-datagram` as above (IDs `0x0f` / `0x0016`)?
2. The red test of §6: transport characterization in-process plus functional node tests, and the numbers from STAND-1 — or wait for the cell?
3. Layer hint: a parameter of `SendDatagramVia` set by the call layer (touches `services/call`), or audio-first only inside the mux?
