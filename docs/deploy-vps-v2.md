Русская версия: [deploy-vps-v2.ru.md](deploy-vps-v2.ru.md)

# A protocol v2 node on a VPS

This guide takes an empty server to a working EchoFog v2 node: a relay, a mailbox and a DHT server,
optionally an exit. Every path, variable name and port here was checked against the files of the `v2`
branch: `deploy/v2/.env.example`, `deploy/v2/docker-compose.yml`, `deploy/v2/entrypoint.sh`,
`deploy/v2/Dockerfile`, `deploy/v2/up.sh` and `deploy/v2/install.sh`. All addresses are placeholders
from the documentation ranges: `203.0.113.10` stands for the public address of your server.

The one-page short way is [deploy-v2-docker.md](deploy-v2-docker.md).

The guide for protocol v1 is [deploy-vps.md](deploy-vps.md).

> **Status.** Protocol v2 is the 0.3.0 line and still experimental: the code has had no independent
> security audit yet. Do not put more TON into a node's wallet than you are ready to lose.

## Quick start

Three commands on a fresh Ubuntu or Debian server, from a root shell with Docker installed (section 3):

```sh
git clone --branch v2 --single-branch https://github.com/AdmiralCore/echofog.git && cd echofog/echofog-core-oss
./deploy/v2/up.sh --advertise 203.0.113.10 --invites
docker compose -p v2 -f deploy/v2/docker-compose.yml -f deploy/v2/docker-compose.up.yml --env-file deploy/v2/.env exec -T node echofog-node v2 invite create --data /data --access 30d --out /data/invite.txt
```

The third command writes the link to `/data/invite.txt`; read it with the same prefix and
`exec -T node cat /data/invite.txt`. Without invitation links, drop `--invites` from the second
command and the third command with it.

`up.sh` writes `deploy/v2/.env` (mode 0600) with only the values that differ from the example, keeps an
existing `.env` as `.env.bak.<date>`, pulls the image, starts the node, waits for the healthcheck to
report `healthy` and prints `v2 status --plain`, the path of the recovery phrase
(`/data/recovery-phrase.txt` in the volume) and, with `--invites`, the invitation command.
`--cover node.example.org:443 --site /srv/echofog-site` adds a public card, `--test` is a throwaway
run on the first free UDP pair from 8443, and `--dry-run` shows every command first. Open 443/tcp and
443/udp in the firewall and in the provider's panel before expecting peers; invitations take 444/udp
(445/udp with a cover), and the test run uses its own ports instead.

The flags shape the profile at the first start: a later run on the same volume changes neither the
listeners nor `ECHOFOG_ROLES`, so new options need an empty volume.

The rest of this guide is the same path with every step explained, and section 12 is the native
installer.

## 1. What you get and what you need

The node takes the roles you give it: it relays calls and messages between people who cannot connect
directly, keeps messages for people who are offline, and holds a part of the DHT (the network's
shared address book). Roles are listed in `ECHOFOG_ROLES`; see [Run a node](run-a-node.md) for what
each one costs in traffic.

The container runs as an unprivileged user with a read-only root file system, no Linux capabilities
and no way to gain privileges. The operator API stays on loopback inside the container and is reached
through `docker compose exec`; no operator or debug port is published. The profile (identity,
`server.json`, operator token) lives in the `echofog-v2-data` volume at `/data`.

Without a cover site the node has **no public card**: it serves the people who already have its link
over noise3 and nothing else. It then listens on UDP only, so a TCP check on 443 is refused even
though the node is healthy. A public card needs both a domain that points at the server and a folder
with the operator's own site.

What the server needs:

- Ubuntu 22.04 or newer, or Debian 12 or newer, with root access.
- A public IPv4 or IPv6 address that the Internet can reach on the published ports. On some clouds
  the machine's own interface has a private address and the public one is NATed in front of it; that
  works as long as the provider forwards the ports.
- Port 443 reachable over **TCP and UDP**. The compose file caps the container at 1 GB of memory and
  512 processes, so plan at least that much free memory.
- Free disk for Docker and the image. This guide gives no fixed figure because the image changes with
  every build; check `df -h /` before starting. The node's own data is small, and the compose file
  caps container logs at 100 MB (five files of 20 MB).

## 2. Prepare a clean server

The commands below assume a root shell (`sudo -i`); prefix `sudo` if you work as an ordinary user.
Start with the system packages:

```sh
apt update && apt -y upgrade
apt -y install ca-certificates curl
```

Check the clock. A peer rejects a handshake when the two clocks differ by more than ten minutes, and
the cover certificate is checked against the system time:

```sh
timedatectl status        # "System clock synchronized: yes"
```

If it is not synchronised, install and enable a time service:

```sh
apt -y install systemd-timesyncd && timedatectl set-ntp true
```

Check the disk:

```sh
df -h /
```

## 3. Install git and Docker

The node is run from a git clone and from the published container image, so both are needed. Docker
is installed from Docker's own repository, which ships the `compose` plugin; the distribution
packages are older and may not have it. The commands below work on Ubuntu and Debian: `ID` in
`/etc/os-release` is `ubuntu` or `debian`, matching the repository paths.

```sh
apt -y install git
install -m 0755 -d /etc/apt/keyrings
. /etc/os-release
curl -fsSL "https://download.docker.com/linux/${ID}/gpg" -o /etc/apt/keyrings/docker.asc
chmod a+r /etc/apt/keyrings/docker.asc
echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/${ID} ${VERSION_CODENAME} stable" \
  > /etc/apt/sources.list.d/docker.list
apt update
apt -y install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
```

Check that the daemon and the compose plugin work:

```sh
docker version
docker compose version
docker run --rm hello-world
```

`hello-world` prints a greeting and removes itself. If it fails, fix Docker before going further;
nothing below will work.

An alternative is Docker's convenience script from `https://get.docker.com`. It installs the latest
release without pinning and without a signed apt source of your own, so read it before running it if
you use it.

The commands in this guide are for a root shell. If you work as an ordinary user, either prefix
`sudo` or add the user to the `docker` group and log in again:

```sh
usermod -aG docker youruser
```

Membership in the `docker` group is equivalent to root on this host: it allows starting a container
that mounts any host path. Keep that in mind on a shared machine.

## 4. Clone the `v2` branch

The repository holds both products and both protocols. The v2 node is on the `v2` branch; `main` and
`dev` still build the v1 node (`echofog-node run`). Clone only the branch you need:

```sh
git clone --branch v2 --single-branch https://github.com/AdmiralCore/echofog.git
cd echofog/echofog-core-oss
```

Check that you are on the right branch:

```sh
git branch --show-current     # v2
git log -1 --oneline
```

The container image is built by the `node-image` workflow from this branch and published as
`ghcr.io/admiralcore/echofog-node`. The tag `v2-dev` follows every push to `v2`; the tags `latest`
and `dev` are the v1 node and are not used here. Every build also gets `sha-<commit>`, which is what
you pin when you want updates only on purpose.

## 5. Configure `deploy/v2/.env`

```sh
cp deploy/v2/.env.example deploy/v2/.env
```

Pick the Compose command for your setup; the guide uses `$DC` for it from here on. Without a cover it
is the base file; with a cover add the override described below:

```sh
# no cover
DC="docker compose -f deploy/v2/docker-compose.yml --env-file deploy/v2/.env"
# or, with a cover and a mounted site
DC="docker compose -f deploy/v2/docker-compose.yml -f deploy/v2/docker-compose.site.yml --env-file deploy/v2/.env"
```

Edit `deploy/v2/.env`. The values that matter:

| Variable | What to put |
|---|---|
| `ECHOFOG_IMAGE` | `ghcr.io/admiralcore/echofog-node:v2-dev`, or `...:sha-<commit>` to pin a build. |
| `ECHOFOG_ADVERTISE_ADDR` | **Required on the first start.** The public IPv4 or IPv6 address of this server as an IP literal. A name is refused, and the container exits with an error. |
| `ECHOFOG_PORT` | `443`. With a cover, reality2-quic listens here over UDP and reality2-tcp over TCP; without a cover, noise3 listens here over UDP. |
| `ECHOFOG_NOISE_PORT` | `444`. Where noise3 moves when a cover takes `ECHOFOG_PORT`. |
| `ECHOFOG_ROLES` | `relay,mailbox,dht-server`. Roles are comma-separated; an empty value switches every role off. |
| `ECHOFOG_INVITES` | `true` to open one more UDP listener for invitation links. Without a cover it takes `ECHOFOG_PORT+1` (444), with a cover `ECHOFOG_NOISE_PORT+1` (445). |
| `ECHOFOG_COVER` | `node.example.org:443`. The name must resolve to `ECHOFOG_ADVERTISE_ADDR`. |
| `ECHOFOG_SITE_DIR` | `/srv/site`: the folder with the operator's own site. Required together with `ECHOFOG_COVER`; the container refuses a cover without it. |
| `ECHOFOG_COVER_CERT` | Empty means ACME. Otherwise the path of a PEM bundle with the domain's chain and private key, inside the container. |
| `ECHOFOG_ACME_ACCEPT_TOS` | `true` records your acceptance of the CA's terms. `false` refuses ACME and requires a certificate. |
| `ECHOFOG_ACME_EMAIL` | Optional contact for ACME. |
| `ECHOFOG_ACME_CHALLENGE` | Empty means `tls-alpn-01`, which needs TCP 443. `http-01` also needs TCP 80. The CA validates `tls-alpn-01` on port 443 of the domain, so a cover moved to another port needs `http-01` or a certificate. |
| `ECHOFOG_GOMEMLIMIT` | The soft memory limit of the node, about 70 % of the memory the node may use (the smaller of the machine's and `mem_limit` in the compose file). The default `700MiB` fits `mem_limit: 1g` and a 1 GB machine. With more of both, raise it, for example `1400MiB` for 2 GB. |
| `ECHOFOG_DATA_DIR` | Leave `/data`. The profile lives in the volume mounted there. |

**The exit role.** `exit` in `ECHOFOG_ROLES` shares this server's connection: other people's traffic
leaves the Internet from this IP address and the legal responsibility for it is the operator's. Turn
it on only on a server and in a country where you may do that, and read your hoster's terms first.
Details: [Run a node](run-a-node.md#about-running-an-exit).

**Roles, cover and invitations are applied once, when the profile is created.** After that the node
reads `/data/server.json`, and changing `.env` no longer affects them (the image tag and the published
ports do still come from `.env`). Plan these values before the first start. To change them later,
stop the container and edit `server.json` (it carries comments) in a temporary container that mounts
the same volume:

```sh
$DC stop node
docker run --rm -it -v v2_echofog-v2-data:/data alpine sh -c \
  'vi /data/server.json && chown 1000:1000 /data/server.json && chmod 600 /data/server.json'
$DC start node
```

Replace the volume name with the one `docker volume ls` shows. Do not create a new profile just to
change a role: when the folder already holds a profile, `init` stops with "already holds a server
profile" and changes nothing. The identity is lost only on an empty volume, that is, after `$DC down -v`
(section 10).

To add invitations to an existing profile, the key `server.json` needs is:

```json
"invite_listen": { "suite": "noise3", "bind": "0.0.0.0:445", "advertise": "203.0.113.10" }
```

Then publish the same port in the override (see below).

The limits of the relayed circuits, for one session and in all. These are the numbers a server takes
by itself; add the key to `server.json` only to change them:

```json
"relay": { "per_session": 256, "total": 2048 }
```

The limits of the mail a node with the `mailbox` role holds for people who are away. These are the
numbers a server takes by itself; add the key to `server.json` only to change them, then restart the
node:

```json
"mail": { "quota_per_recipient": "20MB", "quota_per_sender": "512MB", "max_total": "2GB" }
```

`quota_per_recipient` is what waits for one recipient, `quota_per_sender` is what is taken in a day
from one node that hands mail over for its senders, `max_total` is all the mail held. A size is a
number of bytes or a whole number with `KB`, `MB` or `GB` (steps of 1024). A wrong value stops the
start with an error that names it. Mail is kept for 14 days; that is not a setting. The node writes
the limits it runs with to its log at the start (`mailbox: limits`).

What the sender sees when a mailbox does not take a letter. These lines are in the journal of the
sender's app, not of the node: `state=deposit-refused` with the class `quota` (the queue or the node
takes no more for now), `refused-by-anchor` (the node refused it), `unknown-queue` (the node does not
know the queue), `no-relays` (no relay to forward it), `dial` (no way to the node). The letter is not
lost and is tried again; the window shows it as not delivered, "the recipient's mailbox is unavailable",
and a waiting one with a short reason under the message ("No relay — waiting for a connection" and
others).

A letter to someone else's mailbox goes through another relay: the forwarding one (F) and the keeping
one (M) are different nodes, so that the keeper does not see the sender. The line `single-hop-mail`
means there is nobody to forward: there is no other mail relay (the letter goes straight to M) or all
others refuse for now (the letter waits through up to 10 minutes of retries, then goes straight).
Run more than one mail node, preferably in different networks.

For a `ws2` listener behind a CDN, `server.json` can say how the node learns the caller's address.
Without the key it takes no address for such callers. The example uses the header of Cloudflare;
the networks in it are documentation placeholders. Replace them with the whole current list that
Cloudflare publishes at <https://www.cloudflare.com/ips/> (the list changes).

```json
"ws2_proxy": {
  "client_ip_header": "CF-Connecting-IP",
  "trusted_proxies": ["192.0.2.0/24", "2001:db8::/32"]
}
```

The header is read only on a connection that comes from one of `trusted_proxies`, and only when it
arrives once and holds one IP address; lists such as `X-Forwarded-For` with several entries are
refused. Anything else leaves the caller without an address, and a bad header from a trusted network
is logged at most once a minute. The address is used by the per-address limits, the mailbox quota and
the peer book. The header carries no port, so for clients behind the CDN the node sends neither the
observed address (`observed`) nor the address for a direct connection (`PEER_ADDR`).

### Entry lines, the link and its file

`v2 entry --data /data` prints one permanent line per carrier: `noise3://…` for a noise3 listener
and `reality2-tcp://…?mask=…&sni=…&device=…` / `reality2-quic://…` for the camouflaged listeners.
The camouflaged lines carry the cover's masking key, not the noise3 key; `ws2` has no bare-address
form and is not printed. With a cover these lines are a permanent entry for your own clients;
without one they are an address only, and `entry` says so on stderr.

`v2 status --plain` prints one field per line without the panel's frame, and `v2 link --data /data`
prints the node's join link as one line. The installer also runs `v2 link` inside the container and
writes the same link to `/data/join-link.txt` (mode 0600, readable by the node user only) with the
reminder to copy it and delete the file; when the node has no public link, it says so and points at
invitations instead of printing an empty line.

### The cover site and Docker

`deploy/v2/docker-compose.yml` mounts nothing but the data volume, so a host folder is not visible
inside the container. The node needs `ECHOFOG_SITE_DIR` to be a path inside the container, and that
folder has to be mounted. Add an override file:

```yaml
# deploy/v2/docker-compose.site.yml
services:
  node:
    volumes:
      - echofog-v2-data:/data
      - /srv/echofog-site:/srv/site:ro
    ports:
      - "445:445/udp"   # only with ECHOFOG_INVITES=true and a cover
```

Both mounts are listed on purpose: the container needs the profile volume and the site. The site is
mounted read-only, so the container's read-only file system stays as it is. Put the site in
`/srv/echofog-site` on the host and keep it world-readable: the container's user must be able to read
it, and a public site is not a secret. Then set `ECHOFOG_SITE_DIR=/srv/site`. If you use your own
certificate, mount it the same way and point `ECHOFOG_COVER_CERT` at the path inside the container.

The invitation port deserves attention: the base compose file publishes `ECHOFOG_PORT` (TCP and UDP)
and `ECHOFOG_NOISE_PORT` (UDP) only, so with a cover and invitations the listener on 445 is not
reachable until the override publishes it. Without a cover, invitations use 444, which the base file
already publishes.

### Before publishing: check the cover

Run the preflight before the first start, with the name, the address and the site folder but no
profile yet:

```sh
echofog-node v2 doctor --cover node.example.org:443 --advertise 203.0.113.10 --site-dir /srv/echofog-site
```

After the profile exists, the bare flag takes the cover and the site folder from `server.json`:

```sh
$DC exec node echofog-node v2 doctor --data /data --cover
```

The check sends DNS, one TCP probe, one TLS handshake and one GET, all to the cover's own name and
address, and prints one line per rule with the reason and the fix. The A/AAAA record (a CNAME is
followed) must lead to `ECHOFOG_ADVERTISE_ADDR`. TCP 443 must answer. The handshake must be TLS 1.3
with `h2` in ALPN, and the certificate must chain to the system roots, name the cover and not be
self-signed; fewer than 14 days left is a warning. `GET https://<cover>/` must answer 200 with HTML,
`index.html` must be in the site folder, and the folder must be mounted into the container. The
folder is required: pass the path the node sees (`/srv/echofog-site` on the host, `/srv/site` in the
container); with no folder at all the site line is an error. Exit code 0 means no errors (warnings
are allowed), 1 means at least one error.

A free name works the same way. DuckDNS gives `name.duckdns.org`: point it at the server's address,
wait for the record, then check:

```sh
echofog-node v2 doctor --cover name.duckdns.org:443 --advertise 203.0.113.10 --site-dir /srv/echofog-site
```

### Your own signed list of entry nodes

The list is a text file of entry lines (section "Entry lines", `#` for comments) signed with a list key.
The format and the rules of acceptance: [bootstrap-list.md](protocol/v2/bootstrap-list.md). Run the
commands from `echofog-core-oss`, on your own machine, not on the node:

```sh
go run ./cmd/efv2-release keygen --out ./list
go run ./cmd/efv2-release bootstrap-sign --list entries.txt --key ./list.key --seq 1 --not-after "$(date -d '+90 days' +%s)" --out entries.bin
go run ./cmd/efv2-release bootstrap-verify --keys "$(cat ./list.pub)" entries.bin
```

Keep the private key `list.key` offline and out of git. Each next list takes a larger `--seq`.
**Only builds that have your public key compiled in accept the list** (a source build has no keys):
other people's apps will not enter through it. How to build with your list is §6 of the same file.
Give users of an ordinary build an entry line or a link.

## 6. Firewall and the provider's panel

Allow SSH first, or you will lock yourself out. Check the SSH port your provider uses before running
these commands.

```sh
apt -y install ufw
ufw allow 22/tcp
ufw allow 443/tcp
ufw allow 443/udp
ufw allow 444/udp
ufw allow 445/udp     # only with invitations and a cover
ufw enable
ufw status
```

If the server is at a cloud provider, the same ports must be open in its own firewall or security
group; `ufw` alone is not enough. UDP matters as much as TCP: the main path is QUIC over UDP, and a
node whose UDP port is closed looks alive but gets no peers. A blocked UDP port cannot be tested with
a simple connection check, because nothing answers either way.

`up.sh` prints this exact list and ready `ufw` and `gcloud` commands for the configuration it
wrote: the invitation port depends on the cover and on `ECHOFOG_PORT`, so take the numbers from that
output instead of deriving them here.

## 7. Start the node

`$DC` is the shorthand chosen in section 5. Check what Compose is about to do, then pull and start:

```sh
$DC config
$DC pull
$DC up -d
```

`config` prints the resolved configuration, including the environment from `.env`: check the image
and the published ports before the first start, and do not paste the output into a public issue. The
image is published for `linux/amd64` and `linux/arm64`; on another architecture build it
from `echofog-core-oss` with `docker build -f deploy/v2/Dockerfile -t echofog-node:v2-local .` and set
`ECHOFOG_IMAGE=echofog-node:v2-local`.

On the first start the entrypoint creates the profile in the volume and then runs the node. Watch it:

```sh
$DC ps
$DC logs -f --tail=100 node
```

`ps` shows the container and its health. The image has a healthcheck that runs
`echofog-node v2 status --data /data` every 30 seconds, with a 40-second start period and three
retries: `healthy` means the node is up and its operator API answers on loopback, `unhealthy` means
the process is running but the API does not answer, and `starting` is normal for the first seconds.
`logs` is where the reason for a restart loop appears; the most common one is a missing or malformed
`ECHOFOG_ADVERTISE_ADDR`.

The node journals every refused incoming session by class (`no-cover`, `suite`, `handshake`,
`access`, `rate-limit`, `policy`, `timeout`, `other`), never with an address or a key. The line is
written at `debug`, so the journal is off at the default `info`: set `ECHOFOG_LOG_LEVEL=debug` in
`deploy/v2/.env` (or pass `--log-level debug` to `echofog-node v2 run`) and restart the node when a
peer cannot connect. The same flag takes `warn` and `error`; an unknown name is refused before the
profile is opened.

If `pull` is refused with a permission or "denied" error, the package may need an authenticated
request. Create a GitHub personal access token with the `read:packages` scope and log in; the command
asks for the token, so it does not land in the shell history:

```sh
docker login ghcr.io -u <github-user>
```

Do not put the token into `.env`, a script or the repository. A "manifest unknown" error instead
means the tag does not exist; check `deploy/v2/.env` and the image's tags.

## 8. First start: recovery phrase, status, invitations, card

The recovery phrase is written once to a file in the volume and never to the container log. Copy it
somewhere safe, then delete the file:

```sh
$DC exec node cat /data/recovery-phrase.txt
$DC exec node rm /data/recovery-phrase.txt
```

The phrase restores the node ID. Anyone who has it controls the node; keep it off the server.

To restore a lost node, follow sections 2–6 on the new server with its own `deploy/v2/.env`. Do not
run `up.sh` or section 7: a start creates a **new** node, and restore then refuses the volume. Put
the phrase, **only its words** (not the whole `/data/recovery-phrase.txt` with the lines around
them), into the file `recovery-phrase.txt` and run this while the data volume is still empty:

```sh
$DC run --rm -T node v2 restore < recovery-phrase.txt
```

The command takes the configuration from `.env`, as the first start does, and prints the node ID.
**Go on only if it succeeded and the ID is that of the lost node**: after a failure `up -d` would
create a new node, and another valid phrase gives another node (to try again, remove the volume,
section 10). The restored node has no device list until it takes the account over: this removes every
other device of that account, the lost server among them. Then:

```sh
$DC run --rm -T node v2 takeover --confirm-wipe-other-devices
```

```sh
$DC up -d
rm recovery-phrase.txt
```

The device keys are new, so hand out the entry line, links and invitations again; passes,
invitations and stored messages of the lost node do not come back. Without Docker the command is
`echofog-node v2 restore --mnemonic-file FILE --data DIR`, followed by the `--preset` or `--listen`
flags of `v2 init`; it makes the profile only, not a service, and `v2 setup` and `v2 install` do not
take over an existing profile. Do not use `echofog-node restore` or the desktop app for a server
phrase: they give another account.

Look at the node:

```sh
$DC exec node echofog-node v2 status --data /data --plain
$DC exec node echofog-node v2 doctor --data /data
```

`status` shows the roles, the carriers, sessions, traffic, the cover and certificate, and the public
link when the node has a public card. `--plain` drops colour, which keeps the output readable in a
log. `doctor` checks the configuration, file permissions, the ports, the clock, free disk space, the
cover (domain, site folder, that the site is the operator's own) and its certificate; it sends nothing
out unless you add `--dns`. When the node is running, it reports the ports as held by the node rather
than trying to bind them.

Invitations need `ECHOFOG_INVITES=true` **at the first start**; with the default `false` the node
answers that invitations are not configured. Create one with an access term:

```sh
$DC exec node echofog-node v2 invite create --data /data --access 30d
$DC exec node echofog-node v2 invite list --data /data
```

`invite create` prints the link; `--access 30d` is how long the person may use the node, `--link 7d`
would limit the link itself, and `--max-entries` limits how many people may use it. Hand the link over
a channel you trust. The link itself lives at most 30 days, the same as its card; a longer `--link`
is refused.

Check a link offline before handing it over:

```sh
$DC exec node echofog-node v2 link check 'echofog://join?...'
```

It prints `ok`, `expired`, `damaged`, `other version`, `not a link` or `clock`. `clock` means the
time on this device differs from the node's: synchronise it and open the same link again. The same
verdict is a doctor line: `v2 doctor --data /data --link LINK`.

**The public card.** With a cover, `status` prints the public link (and the matching entry for a node
list) once the card is issued. `v2 status --plain` prints each field on its own line and never
breaks the link across lines; `v2 link --data /data` prints the link alone. That needs the domain's
DNS to point at `ECHOFOG_ADVERTISE_ADDR`, the site folder to have content, and the certificate to be
issued. Without a cover there is no public card by design: the node works for its own people over
noise3 only.

The installer's terminal screen draws a QR code for the link when a signed release makes it available
(section 12) and writes the link to `/data/join-link.txt` (mode 0600) with the reminder to copy and
delete the file. The Docker path has no QR command: `up.sh` runs `v2 link --data /data` inside the
container, writes the same link to `/data/join-link.txt` under `umask 077` and prints the link
itself; take it from `status --plain` or `v2 link --data /data` and encode it with any offline QR
tool.

Check that the port is open from outside, from another machine:

```sh
nc -vz 203.0.113.10 443
```

Install `netcat-openbsd` there if `nc` is missing. That proves TCP only. For UDP the honest check is a
peer connecting: `status` shows sessions, and `doctor` reports reachability from the node's own point
of view. If nothing connects, the firewall, the provider's panel or a wrong `ECHOFOG_ADVERTISE_ADDR`
is the cause.

## 9. Updating

```sh
git pull --ff-only
$DC pull
$DC up -d
```

`git pull` updates the compose file, the example configuration and this guide; `pull` fetches the
image the tag points at; `up -d` recreates the container if anything changed. The profile stays in the
volume, so the identity, the configuration and the wallet survive.

To pin a build, set the image to its commit tag, for example
`ECHOFOG_IMAGE=ghcr.io/admiralcore/echofog-node:sha-1234567`, and run `$DC pull && $DC up -d`. An
update is then a deliberate change of that line. To roll back, put the previous `sha-` tag back and
run the same two commands: the data in the volume is not touched. If `git pull` changed
`docker-compose.yml` or the entrypoint, read the diff before starting the new image.

Back up the volume before a version change you are unsure about. `docker volume ls` shows the volume
name (Compose prefixes it with the project name, `v2_echofog-v2-data` by default); this copies the
profile out into the current folder, using the `tar` that the `alpine` image ships:

```sh
docker run --rm -v v2_echofog-v2-data:/data -v "$PWD":/backup alpine tar czf /backup/echofog-data.tar.gz -C /data .
```

**Do not roll a mailbox node back to a build older than the F/M split.** From that build on the owner of
a queue is kept as an HMAC under the node's salt (record version 3), and an older build does not read
such queues. To go back past it you need a copy of the volume made before the update.

## 10. Removing the node

```sh
$DC down
```

That removes the container and the network. The profile stays in the volume. To delete the data as
well:

```sh
$DC down -v
```

**This deletes the identity and the wallet.** Without the recovery phrase the node cannot be restored,
and any TON on its wallet becomes unreachable. Do this only when you mean it. Then remove the clone:

```sh
cd ../.. && rm -rf echofog
```

## 11. When something does not work

| Symptom | Cause | What to do |
|---|---|---|
| `up` fails with "address already in use" | Another process holds TCP or UDP 443: a web server, a proxy, an older node | `ss -lntup \| grep ':443'`, stop the other process, or set another `ECHOFOG_PORT` and open it in the firewall |
| Container restarts in a loop, log says `ECHOFOG_ADVERTISE_ADDR is required` | The variable is empty | Set the public IP literal in `.env` and `$DC up -d` |
| Log says `must be an IPv4 or IPv6 literal, not a name` | A hostname was put into `ECHOFOG_ADVERTISE_ADDR` | Use the address; the domain belongs in `ECHOFOG_COVER` |
| Log says `ECHOFOG_SITE_DIR is required with ECHOFOG_COVER` | A cover without a site folder | Set `ECHOFOG_SITE_DIR` and mount the folder (section 5), or clear `ECHOFOG_COVER` |
| `pull` is denied | The registry wants an authenticated request, or the tag is wrong | `docker login ghcr.io` with a `read:packages` token, or check the tag |
| No public card, while a cover is set | DNS does not point at the server, the site folder is empty or foreign, or the ACME order failed | `$DC exec node echofog-node v2 doctor --data /data --dns`, open TCP 443 (and 80 for `http-01`), check the site has `index.html` |
| No public card, no cover | That is the design | Add a domain and a site folder, or keep the node for its own people |
| `doctor --cover` reports a DNS mismatch, a closed port or a bad certificate | A tester would not get the cover: the name, the port or the certificate is not ready | Fix the line the check names; section 5 describes the preflight |
| Peers do not connect, `status` shows no sessions | UDP 443 is closed in `ufw` or in the provider's panel, or `ECHOFOG_ADVERTISE_ADDR` is not the address the Internet sees | Open 443/udp in both places; compare the address with the provider's console |
| Invitations are refused | `ECHOFOG_INVITES` was `false` at the first start | Edit `server.json` and add the invite listener (section 5), or, on a node not yet in use, start over with an empty volume; then publish the port |
| An invitation link says "revoked" at once, while `invite list` shows `entries 0/1` | The request never reached the node: the invitation UDP port is closed, or the node is unreachable | Open the exact port `up.sh` printed (`444/udp`, `445/udp`, or `8444/udp` with `--port 8443`) in `ufw` **and** in the cloud panel; `v2 link check LINK` tells a link problem from a network one |
| A link says its card is "too long", "damaged", or the app reports a clock problem | The device clock differs from the node's | `date -u` on the server and on the device; `timedatectl set-ntp true` on the server, synchronise the device, then open the same link again — no new invitation is needed |
| `v2 entry` warns that the line is an address only | The node has no cover (or is hidden), so it has no public card and serves invitees only | Send an invitation link (`v2 invite create`), or add a cover and a site so the line becomes a permanent entry |
| Clock warnings in `status` or `doctor` | Time is not synchronised | `timedatectl set-ntp true` |
| `doctor` reports little disk space | Docker images, logs or the host's own data | `docker system prune`, check `df -h /`; log size is capped by the compose file |
| `exec` says the node is not running | The container is stopped, or the profile has no `operator.addr` | `$DC ps`, `$DC logs --tail=100 node` |
| `cat`, `exec` or a write in `/data` answers `Permission denied`, or `doctor` says a file or folder is open to others | The files in the volume belong to another uid (edited from the host as root) or carry group/other bits, while the node runs as `1000:1000` (`user:` in the compose file) and the entrypoint sets `umask 077` | `$DC stop node`, then in a temporary container `chown -R 1000:1000 /data` plus `chmod 700` on the folder and `600` on its files (section 5), `$DC start node`. Edit `server.json` only that way, then run `$DC exec node echofog-node v2 doctor --data /data` |
| Health is `unhealthy` | The process is up but the operator API does not answer | Read the log; the API writes `operator.addr` in `/data` when it starts |

## 12. Installing without Docker

There is a native path for a server without Docker: `deploy/v2/install.sh` verifies a signed release
and then runs `echofog-node v2 setup`, which creates the service user `echofog`, the data folder
`/var/lib/echofog` (mode 0700) and a systemd unit, and enables the service. It does not change the
firewall by itself: it prints the commands and runs them only with `--open-ports`.

**It is not usable yet, and this guide does not pretend otherwise.** The `install.sh` in the repository
is a template: its release key block is `PLACEHOLDER`, so the script stops instead of verifying
anything. The open-source build of `echofog-node` also carries no release keys, so `v2 setup` stops
with "this build has no release keys". Both become usable when a signed release exists with the key
block in place; the trust root, the `min_version` rule and key rotation are described in
[Release trust](release-trust.md).

When a signed release exists, the working order is this:

```sh
curl --proto '=https' --tlsv1.2 -fsSL -o install.sh https://example.org/install.sh
sha256sum install.sh               # compare the value with the site and the README
sh install.sh --fingerprint        # the same whole-file SHA-256, then the fingerprint of the key block
ECHOFOG_RELEASE_URL=https://example.org/releases/v2 sh install.sh --preset relay --advertise 203.0.113.10
systemctl status echofog-node      # the setup enabled and started the service; this is its state
```

The first value that `--fingerprint` prints is the SHA-256 of the whole file, the one published on
the site and in the README; the second line is the fingerprint of the key block, which
[Release trust](release-trust.md) describes together with the `min_version` rule. The command is a
cross-check and not a proof: a changed script can print anything, so the value to compare is the one
from the site and the README. Run the installer as root: it creates the service user, the data
folder and the systemd unit, then enables and starts the service. The `--start` flag belongs to the
older `v2 install` command, and `v2 setup` neither takes it nor needs it. A rollback to an
older version needs `--allow-rollback`, and only down to the signed `min_version`; below it, never.
The script checks the signatures of `release.txt` (at least two of the three release keys) and
compares the size and SHA-256 of the binary with that record; the setup starts only after that. Never
pipe a download into a shell. Until then, Docker is the working path, and this is also why section 7
is the one to follow.
