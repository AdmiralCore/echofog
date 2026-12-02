# Explicit links under D21, and the client's own country (JOIN-POLICY-SPEC-1)

**Status: DRAFT until the TEO decision.** Class A. Nothing here changes a wire byte, an object or a
frame. `wire.md` §1 (D21) and the T6.4 policy are not edited by this file; §5 lists the text the
TEO would apply if the recommendation is taken. Source: the pilot report PILOT3-JOIN-1 (causes 1–2,
findings 1, 2, 3, 5).

## 0. The problem

A desktop client given an invitation link to a node across the border connected only after the user
set the country by hand:

1. The invitation card carried only `noise3`. D21 rule 4 drops every unmasked suite across a border,
   so `carrier.Plan` returned the relay attempt only; with no relay the dial failed locally, no
   packet left, and the UI said "the node does not answer" (class `other`).
2. The client did not know its own country: the public address is decided only when two peers in
   different /16 networks agree (wire.md §7.2), and a fresh client with one node has one. The
   unknown row of T6.4 then allowed TCP-shaped suites only; the explicit dial is exempt (V2-FIELD-1),
   but the automatic repair of the same session is not, so the session did not come back.
3. `carrier.Plan` ignores the user's country setting: D21 "same country" uses only the GeoIP of the
   initiator's addresses, although wire.md §1 rule 3 names the setting as a source. "Do not specify"
   (`CountryNone`) is also ignored by D21.

## 1. Explicit links and D21 (decision: variant A3 below)

### 1.1 Rule

An explicit dial (`DialOpt.Explicit`: an invitation or contact link, a user's entry line) follows
D21 rules 1–4 **unchanged**. Naming a link exempts it from the T6.4 country policy (V2-FIELD-1); it
never makes an unmasked suite acceptable across a border or towards an unknown country, and never
lifts the server rule or `domestic-only`.

### 1.2 Named local refusal

When the direct plan is empty only because of the border (the card has a usable `noise3` address
that rules 2–4 exclude, and no camouflaged one), the dial fails with `carrier.ErrBorderNoCamouflage`
(it wraps `ErrNeedRelay`, so a held relay is still tried first). No packet is sent to the peer. The
journal class is `border` (local, never with an address). The UI text says that the link works only
inside one country and that a link with a masked address is needed (JOIN-ERR-1 writes it).
`carrier.Refusal(card, info)` explains an empty plan: `nil`, `ErrBorderNoCamouflage` or
`ErrNeedRelay`. A `domestic-only` card with no address in the initiator's country is a border refusal
too (no relay can help); an address left out by `udp=blocked`, scope or a missing SNI/port gives
plain `ErrNeedRelay`.

### 1.3 Repairs and redials of a user-named session

A session opened by an explicit dial keeps the mark: its repairs and redials (`repair.go`, session
redial) are explicit for T6.4. D21 still applies to them, and the card is the one the session was
opened with. A session of an automatic dial stays automatic. This covers both branches of a repair:
the redial (`established` with `repairOptFor(sid)`) and the new path of path-migration
(`addPathTo`, which today plans with `planInfo()` and applies the policy whatever `opt.Explicit`
says; it must plan with `planInfoFor(opt.Explicit)` and skip the policy for an explicit path, as
`node.dial` does).

### 1.4 Issuer side (not wire)

`invite create` on a node that has a camouflaged listener puts it into the invitation card; an
invitation whose card would carry only `noise3` is created only with an explicit "inside my country
only" choice, and the CLI says so. (The pilot invitation pointed at a noise3 port by configuration.)

### 1.5 Variants considered

| | A1: explicit link opens noise3 across a border | A2: strict D21, named refusal | **A3 = A2 + §1.3, §1.4, §2** |
|---|---|---|---|
| Passive DPI | fully random UDP (600–1200 B Init) from the user to a foreign IP: the FET class (security.md R4); the user is singled out | nothing sent | camouflaged suites only across a border |
| Active probe of the node | unchanged (noise3 is silent without the key) | unchanged | unchanged |
| A foreign node | learns nothing new | nothing | nothing |
| A pasted foreign noise3 link | the link's author makes the user send FET-UDP to any IP of the author's choice (a tagging sink); also breaks S9 for server-role invite cards | the link fails locally, named | same as A2 |
| Pilot outcome | works, at the cost above | refused with a clear reason; the operator issues a masked link | as A2, plus the session comes back after a restart (§1.3) |

A1 changes the meaning of D21 (a TEO decision) and weakens indistinguishability, the stated priority;
it is not recommended. A "consent" form of A1 (a warning per link) has the same tagging sink.

## 2. The client's own country

### 2.1 One value for D21 and T6.4

`Runtime.OwnCountry()` (user setting > GeoIP of the confirmed public address > GeoIP of a public
local address > platform hint) is the initiator's own country of D21 rule 3 as well. It reaches
`carrier.Plan` as `LocalInfo.OwnCountry`; when it is set it replaces the GeoIP of `Addrs` in the
same-country test. The user's "do not specify" sets `LocalInfo.CountryUnknown`: every responder is
across a border. The responder's country comes from the offline database only; a country unknown to
it stays a border whatever the setting says. Implementation note: `OwnCountry()` reads the local
addresses through `planInfo()`; `planInfoFor` must not call `OwnCountry()` back (read
`localAddrList()` in `OwnCountry` instead), or the two recurse.

Strict reading (question to TEO, §6 Q2): the **platform hint** (Android `networkCountryIso`) decides
the T6.4 row but is not positive knowledge for D21; with only a hint, `OwnCountry` is not passed to
`Plan` and the GeoIP of `Addrs` decides as today.

### 2.2 Sources

| Source | Wire change | Verdict |
|---|---|---|
| Offline GeoIP (built in, DB-IP Lite, 6.8 MiB, IPv4+IPv6, already in every build incl. Android) of the confirmed `OBSERVED_ADDR` (two /16 networks) | none (wire.md §7.2 exists) | source, as today |
| GeoIP of a public local address | none | source, as today |
| Android `networkCountryIso` | none | hint (T6.4 only), `SetCountryHint` exists, no caller yet (T12.x) |
| OS time zone, locale | none | **not a source** (T6.4c): shared by many countries, wrong under VPN and abroad |
| User setting / "do not specify" | none | strongest source (V2-FIELD-1) |
| Online GeoIP, STUN | — | forbidden (K7, D20) |

### 2.3 One observer: a suggestion, not a source

While the observer has reports from one network only, the GeoIP of the leading reported address is
`Runtime.SuggestedCountry()` (needs a new read-only `session.Observer` method that returns the leading
reported address below the `MinPublicGroups` threshold). It never becomes `OwnCountry` by itself: one peer must not move the
client to a looser row or open noise3 by lying in `OBSERVED_ADDR`. The UI offers it ("The country
looks like RU, by the address one node reported. Confirm?"); confirming calls `SetCountry`. The
same prompt is shown after a refusal of class `policy` or `border` (finding 3, JOIN-ERR-1).

### 2.4 Errors of the country

- GeoIP wrong or a VPN on: as today for the auto source; a wrong "same country" only allows noise3
  where the database says both ends are in one country. The setting and "do not specify" override.
- The user sets a wrong country: their own statement; "do not specify" is always available.
- What nodes learn: nothing. The country never leaves the device (no field, no frame, not in cards);
  `OBSERVED_ADDR` is already sent by every peer.

### 2.5 The unknown row

Unchanged (T6.4c, TEO 2026-11-06): TCP-shaped suites only for automatic dials. With §1.3 and §2.3 the
pilot case no longer needs it loosened: the explicit dial and its repairs are exempt, and the first
session yields a suggestion. Whether `reality2-quic` may join the unknown row is §6 Q4.

## 3. Behaviour table (red tests, commit of JOIN-POLICY-SPEC-1)

| Test | Package | Checks |
|---|---|---|
| `TestPlanUsesTheOwnCountrySetting` | carrier | setting RU, no addresses, RU responder → noise3 |
| `TestPlanOwnCountryOutranksAddrGeoIP` | carrier | setting DE, local RU, RU responder → relay only |
| `TestPlanCountryUnknownIsABorderEverywhere` | carrier | "do not specify" → no noise3, camouflaged kept |
| `TestPlanOwnCountryDoesNotGuessTheResponder` | carrier | guard: responder unknown to GeoIP stays a border |
| `TestPlanServerAcrossBorderStaysCamouflagedWithSetting` | carrier | guard: server rule unchanged |
| `TestRefusalNamesTheBorder` | carrier | `Refusal`: border (noise3, domestic-only) / plain relay (scope, udp=blocked) / nil |
| `TestBorderRefusalIsItsOwnClass` | node | class `border` |
| `TestExplicitNoise3AcrossBorderIsANamedLocalRefusal` | node | explicit link, noise3 only, no relay → no packet, named error, class `border` |
| `TestOwnCountrySettingReachesTheCarrierPlan` | node | setting RU, no address → noise3 to an RU peer |
| `TestCountryNoneKeepsNoise3OutOfThePlan` | node | "do not specify" → no noise3, camouflaged tried |
| `TestCountrySettingOutranksAddrGeoIPInThePlan` | node | setting DE, local RU → no noise3 to RU, camouflaged tried |
| `TestOneObserverSuggestsACountryButDoesNotDecideIt` | node | one observer: suggestion RU, `OwnCountry` unknown |
| `TestRepairOfAnExplicitSessionStaysExplicit` | node | `repairOptFor` (the repair loop already reads it) keeps `Explicit`; automatic stays automatic |
| `TestExplicitNewPathIsNotCutByTheUnknownRow` | node | path-migration branch: an explicit new path tries the UDP camouflaged suite; no noise3 across the border |
| `TestPlatformHintAloneDoesNotOpenNoise3` | node | guard for Q2 = strict: a hint alone does not open noise3 (flip if the TEO answers otherwise) |

## 4. Security review

Scope: `carrier.Plan` inputs, `node` dial/repair options, country sources. Boundaries: user input
(link, setting) → runtime; peers (`OBSERVED_ADDR`) → observer → country; runtime → network (which
suite is sent where). Assets: indistinguishability of the user's traffic, the route policy, the
user's IP and country (never sent).

| # | Abuse case | Severity if open | Answer |
|---|---|---|---|
| 1 | A pasted noise3 link makes the user send FET-UDP across a border (tagging) | High | §1.1: D21 unchanged for explicit dials; refusal is local, nothing sent |
| 2 | A server-role invite card with noise3 only, dialed across a border | High | server rule untouched (guard test) |
| 3 | One hostile peer lies in `OBSERVED_ADDR` to set the country (looser row, noise3 across a border) | High | §2.3: one network only suggests; two /16 networks decide (wire.md §7.2) |
| 4 | The setting is used to guess the responder's country | Medium | responder only from the offline database (guard test) |
| 5 | "Do not specify" silently ignored by D21 | Medium | `CountryUnknown` → border everywhere |
| 6 | Explicit mark spreading to automatic dials (DHT/PEX of the same device) | Medium | only repairs of the session the explicit dial opened, same card; automatic dials of the device stay under T6.4 |
| 7 | Journal or UI leaks the address of a refused link | Low | class only (`border`), as V2-FIELD-1 |
| 8 | Country sent to peers or an online service | High | no field carries it; online GeoIP forbidden (imports test) |
| 9 | Platform hint wrong (data SIM ≠ network) opens noise3 | Medium | strict reading: hint counts for T6.4 only (§6 Q2) |
| 10 | Wrong time zone/locale inference | Medium | not a source |

Residual risk: a user who sets a wrong country gets noise3 where the database says the responder is
in that country; the setting is the user's own statement. A confirmed public address of a VPN exit
gives the exit's country (as today).

## 5. Text for the TEO to apply (if accepted)

- wire.md §1 rule 3, add: "The initiator's own country is one value for D21 and the route policy;
  the user's 'do not specify' makes every responder a border. A platform hint alone is not positive
  knowledge for D21." (the last sentence only if Q2 = strict)
- wire.md §1, new rule 7: "A dial to a peer the user named (a link, an entry line) follows rules 1–4
  unchanged. An empty direct plan caused by the border is a local refusal with its own class; no
  packet is sent."
- T6.4 / V2-FIELD-1: "The exemption of an explicit dial covers the repairs and redials of the session
  it opened."

## 6. Questions to the TEO

1. Confirm A3 (D21 unchanged for explicit links); A1 is a change of D21.
2. Platform hint and D21: strict (T6.4 only) or as rule 3 reads today (also D21)?
3. Journal class `border` as a new class, or reuse `policy`?
4. Unknown row: keep TCP-only (recommended) or admit `reality2-quic` as the second suite?
5. Issuer rule §1.4: a CLI default (recommended) or a rule in objects.md for invitation cards?
