# Entry nodes: the signed list and its sources

A fresh profile has to reach the network without the user typing an address. This file says where entry lines come from
and what is trusted. Nothing here is a new protocol frame.

## 1. Sources

| # | Source | Trust |
|---|---|---|
| 1 | `n=` of a join link the user redeems (§5) | none: unsigned |
| 2 | the signed list embedded in the build (§6) | list key |
| 3 | the signed list fetched from the project site and its mirrors (§4) | list key |
| 4 | what the node already learned: PEX and DHT cards, the list carried by a release manifest (objects.md §9) | card signatures / list or release key |

No source is required, and none removes the entries of another or the user's own entries.

## 2. The list

The format is the `EFBL2` signed list: `"EFBL2\0" ‖ seq u64be ‖ not_after u64be ‖ key_len u8 ‖ signer akey ‖ body_len u32be ‖
body ‖ sig`, Ed25519 over every byte before `sig`, at most 65536 bytes. The leading magic separates the domain. The body
is a list of entry lines (one per line, `#` comments). Region and weight are not defined; a later version can carry them
in comment lines, which every reader skips.

A list is accepted only if all of these hold, otherwise nothing changes: the length and layout are exact; the signer is a
current **list key** (§3 names the one exception); the signature verifies; `now < not_after + 60 s`; `seq` is greater than the **highest `seq` of every list verified by
signature** (the embedded one, the stored one, the one applied last), whether its term has passed or not. The accepted
bytes are stored and checked again at every start. The entries of an expired list are not used (then the embedded list
serves, if its term has not passed), but its `seq` is remembered: a short list issued over a long one does not let the
long one come back.

## 3. List keys

The list is trusted under its own key set, separate from the release keys: Ed25519 public keys compiled into the build,
1 to 5, empty in a source build (then no list is trusted and nothing is fetched). The private keys are kept offline by
the project owner. The one exception stays as objects.md §9 has it: the list field of a release manifest is also accepted
under a release key (and the stored copy of it at later starts). A release key never signs the list of the build or of
the site.
Rotation: a build ships the old and the new key; lists are signed by the new key once builds carry it; a later build
drops the old key. A key that no build carries is dead.

## 4. Site and mirrors

`GET https://echofog.xyz/.well-known/echofog/entries.bin`, then the mirrors in the order of the build
(`https://admiralcore.github.io/echofog/.well-known/echofog/entries.bin`). Rules:

- https only, redirects (at most 3) too; status 200; the body is bounded before it is read into memory;
- the request carries no profile identifier, no cookie, no query; it is made with the browser-shaped TLS client of the
  clock check (handshake.md D36); proxy variables of the environment are never read;
- each mirror has 15 s; the first body that passes §2 wins; a mirror that fails or serves an older list is skipped;
- it runs once at start without delaying anything, then once a day; it does not run without list keys or in anonymous
  mode.

What the site and the path to it learn: the address of the caller, the time, and that this path of this host was asked
for (the host name is visible in TLS). A hostile site or mirror can withhold the list or serve an old one (refused by
`seq` once a newer one is stored); it cannot add or change a node.

## 5. `n=` in a join link

`echofog://join?v=2&card=…[&s=…][&e=…][&n=<base64url-nopad of one entry line>]`. `n` is last; older readers ignore it.

- The line is at most 512 bytes of printable ASCII, one of `noise3`, `reality2-quic`, `reality2-tcp`, **with `device=`**,
  and passes the list parser. A literal IP must be a public unicast address: private, loopback, link-local and multicast ones are refused, and so are
  `0.0.0.0/8`, `100.64.0.0/10`, `192.0.0.0/24`, `198.18.0.0/15`, `240.0.0.0/4`, `::/96`, `64:ff9b::/96`, `2002::/16` and
  `fec0::/10`. A name needs a dot, a last label that starts with a letter, does not begin with `localhost.`, and does not
  end in `.local`, `.localhost`, `.internal`, `.lan` or `.home.arpa`. Names are not resolved at the check.
- An `n` that fails any rule, or appears twice, is dropped and never stored; the link itself still works.
- The line is used when the user redeems the link. It is added beside the signed list and the user's entries (at most 8
  such lines, the oldest leaves), and is dialed without the exemption of a user's own entry: the country rules apply.
- Settings show it as "from a link" and remove it with one button. The "check" button keeps the mark.
- In anonymous mode `n` is not read, not stored, not dialed and not put into new links.
- A node that mints a link may put in the first enabled entry of its official list that satisfies the rules; never one of
  the user's own entries, never its own address.

**Threat.** `n` is not signed: whoever alters or forges a link can point the reader at a node of their own. That node
sees the reader's address and the time of the connection, not the content of anything (sessions with contacts are end to
end). `device=` in the same unsigned string does not protect against this.

## 6. The embedded list

The source tree embeds an empty file and carries no address. A release build replaces it at build time with a signed list
that is not in the repository: `efv2-release bootstrap-overlay --list <file> --keys <public keys> --core <dir> --out <overlay.json>`, then
`go build -overlay <overlay.json> -ldflags "-X …/bootstrap.listKeysSpec=<public keys>"`.

The anchor list of a build (`EFAL2`, handshake.md) is signed by a release key and embedded the same way:
`efv2-release anchors sign --list <file> --key <file> --seq <N> --not-after <unix seconds> --out anchors.bin` (the key may come
from the variable `EFV2_RELEASE_KEY` instead of a file; it is never a command-line value and never in the repository). The
release build copies `anchors.bin` over `internal/v2/bootstrap/release/anchors.bin` in its own copy of the tree and is built with
the release public keys (`-X …/bootstrap.releaseKeysSpec=<public keys>`); the file in the repository stays empty and the signed
one is not committed. A pilot build carries one list with the anchors of pilot3 and weak2, and a changed list takes a higher
`seq`. `efv2 run --anchor-list <file>` gives the node one more list besides the embedded one; the newest list that verifies and
is within its term counts, and a list that does not leaves the one in force.
