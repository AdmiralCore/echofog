# Signed route rules in the release manifest and the network class (SURV-8)

Status: draft for SURV-8. Class A (trust in a signed manifest, route policy). The rules file itself
(format, limits, signature label `echofog/v2/country-rules/1\0`) is described in
`echofog-core-oss/docs/design/country-policy.md`; this text adds how the runtime obtains it and how the
network class is set.

## 1. Carrier: `Release.route_rules` (field 10)

`bytes route_rules = 10;` in `Release` (objects.proto, objects.md §9): the rules file as produced by
`efv2-rules sign`, whole. The field is additive like `bootstrap_list` (9): an older node keeps it as an
unknown field, and the manifest signatures (2 of the key set, D16) cover it. Numbers are not reused.
It is the first time the rules file rides a signed object; the rules stay local policy, no frame depends
on them. Size: at most **8192 bytes** (`MaxManifestRules`), checked before decoding; the manifest limit
of 20480 bytes (registries.md §9) still applies to the whole object, so the entry list and the rules
share it.

## 2. Two signatures, two keys

A rules file reaches the table only if **both** hold: the manifest verifies under the release key set
(release package, unchanged), **and** the file verifies under the rules key (`Config.RouteRulesKey`,
the curator's offline key, separate from the release keys, AD18). No configured rules key means the
field is ignored: the build trusts no rules from the network. A compromise of one key alone cannot
change the table.

## 3. Acceptance (runtime, `node`)

`ParseAt(file, rulesKey, minSeq, clock)` plus: not already expired (`valid_until` is in the future), at
most `MaxValidity` ahead (existing), all limits of the file (≤256 ranges, ranges not wider than /8 and
/16, ≤1024 ASN, ≤64 neighbours). `minSeq` is the `seq` of the active table (0 for the built-in one). Refused:
unsigned or signed by another key, a `seq` below the active one (rollback; equal is a reload), expired,
oversized, malformed. A refusal changes nothing and is logged by class only (no file content). Swapping
the table is one atomic pointer store: each lookup sees the old table or the new one whole; two lookups of one dial may straddle a swap (tables are immutable, a swap changes no wire byte).

Fallback: with no accepted file the **built-in table** decides (worst case, `Default()`); after a file
was accepted a later refusal keeps the last accepted one (it cannot be older than `seq`). An accepted
file that passes `valid_until` stops verifying entries (`allowed_cidrs`) while its `tcp_limit` and
`udp_denied` stay: expiry never loosens (existing rule).

Order and persistence: when a manifest is applied, its `route_rules` (if any) is offered to the node;
after a restart the chain replay offers the last one again, as for `bootstrap_list`. A manifest
without the field leaves the active table as it is. The `seq` floor after a restart is the replayed
file's own `seq`; the manager's own rollback guard keeps an older manifest out.

## 4. Network class

`mobile` / `wired` is a setting, never derived from an ASN: **the client carries no ASN database**
(`mobile_asn` in the file stays data for the curator and is not read by the client). Sources, strongest
first: (1) the user's setting (`SetNetClass`, `Config.NetClass`); (2) the platform report
(`SetPlatformNetClass`, the hook for the SIM/`TRANSPORT_CELLULAR` of T12.8); (3) unknown, which counts
as wired. `ClearNetClass` removes the user's setting so the platform report applies again. The
connection report names the class and its source.

## 5. Security review

Scope: `release` hand-over, `routepolicy` parse, `node` table swap. Boundaries: network (DHT/pex/mirror)
→ manifest verifier → rules verifier → policy table → dial decisions.
Assets: route policy (what a client dials directly), the verified-entry list (H14).

| # | Abuse case | Severity if open | Answer |
|---|---|---|---|
| 1 | Forged or substituted rules via a mirror/DHT | High | manifest threshold (2 keys) **and** rules key; no key → ignored |
| 2 | Rollback to an older file that lacks a block or entry | Medium | `seq` floor; manifest rollback guard; floor survives restart by replay |
| 3 | Expired file kept to pin an old entry list | Medium | not accepted when expired; entries stop verifying at `valid_until`; limits stay |
| 4 | Oversized or hostile file (CPU/memory) | Medium | 8 KiB cap before decode, existing count/width limits, fuzz target |
| 5 | A signed file that loosens the table | High | file can only tighten (existing); no suite or carrier is enabled by it; neighbours decide as foreign |
| 6 | Torn reads while the table is swapped | Low | atomic pointer, tables immutable after parse |
| 7 | Network class forced by the network | Medium | no ASN or remote source: only user or platform input |
| 8 | Log leaks the rule file or the mirror | Low | class-only logging |

Residual risk: a compromise of **both** the release key quorum and the rules key can set `udp_denied`
and entries for any country; the curator's offline discipline (H3a) is the control. `allowed_cidrs`
trusts the curator's field check (H14).

## 6. Tests (red first)

Table from a manifest changes the decision; unsigned / wrong key / lower seq / expired / oversized /
no key are refused and leave the decision unchanged; fallback to built-in; replay after restart;
concurrent swap with `-race`; network class precedence; fuzz of the manifest-rules intake.

## 7. Known limits (SURV-8)

* After a restart the replay offers the last rules file; if it has expired meanwhile it is refused, so
  the built-in table applies (a node that stayed up keeps the expired file's `tcp_limit`/`udp_denied`).
  The built-in table is the worst case, so this is not looser than the default; follow-up if wanted.
* An equal `seq` with other bytes is taken as a reload (country-policy.md); not pinned.
* The rules key is not checked against the release keys at start; the separation is operational.
