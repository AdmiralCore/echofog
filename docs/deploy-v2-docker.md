Русская версия: [deploy-v2-docker.ru.md](deploy-v2-docker.ru.md)

# A v2 node in Docker: one page

The short way for those who have Docker already. The full operator guide (cover with a domain, firewall,
mail and its limits, your own list of entry nodes, the exit role) is [deploy-vps-v2.md](deploy-vps-v2.md).
Addresses below are placeholders of the documentation range: `203.0.113.10` stands for the public IP of your server.

> Protocol v2 is experimental and has had no independent audit.

## What is in the image

- The `echofog-node` binary built from `echofog-core-oss/cmd/echofog-node`, mode `v2 run`.
- A two-stage build: `golang:1.27.3-alpine` and `alpine:3.21` (`deploy/v2/Dockerfile`). No keys or addresses
  go into a layer: the profile is made at the first start in `/data`.
- Linux amd64 and arm64. Runs as `1000:1000` with a read-only file system, `cap_drop: ALL`,
  `no-new-privileges`, limits of 1 GB of memory and 512 processes.
- The volume `/data` is the only place written to: profile, keys, operator token.
- Healthcheck: `echofog-node v2 status --data /data` every 30 seconds; `healthy` means the node runs and the
  operator API on loopback answers.

## Ports

| Mode | What listens | What to open |
|---|---|---|
| no cover (default) | noise3 on `ECHOFOG_PORT` (443) | **443/udp**; for invitations also **444/udp** |
| with a cover (your domain and site) | reality2-quic on 443 (UDP) and reality2-tcp on 443 (TCP), noise3 on 444 | **443/tcp, 443/udp, 444/udp**; for invitations also **445/udp** |

Compose publishes 443 (TCP and UDP) and 444 (UDP); the invitation port with a cover is added separately
(section 5 of the full guide). Open the same ports in the server's firewall and in the provider's panel.

## Start

```sh
git clone --branch v2 --single-branch https://github.com/AdmiralCore/echofog.git
cd echofog/echofog-core-oss
cp deploy/v2/.env.example deploy/v2/.env
```

In `deploy/v2/.env` put the **public IP address of the server** (an IP, not a name) and switch invitations on if you need them:

```sh
ECHOFOG_ADVERTISE_ADDR=203.0.113.10
ECHOFOG_INVITES=true
```

Roles, invitations and the cover apply **once, when the profile is created** (an empty volume). Later only
`server.json` in the volume is edited.

```sh
docker compose -f deploy/v2/docker-compose.yml --env-file deploy/v2/.env up -d
docker compose -f deploy/v2/docker-compose.yml --env-file deploy/v2/.env ps          # wait for healthy
```

The image comes from `ECHOFOG_IMAGE` (default `ghcr.io/admiralcore/echofog-node:v2-dev`). For your own build, from
`echofog-core-oss`: `docker build -f deploy/v2/Dockerfile -t echofog-node:v2-local .` and `ECHOFOG_IMAGE=echofog-node:v2-local`.
For the commands below, set in the same shell (from `echofog-core-oss`):

```sh
DC="docker compose -f deploy/v2/docker-compose.yml --env-file deploy/v2/.env"
```

## Logs and state

```sh
$DC logs -f --tail=100 node
$DC exec node echofog-node v2 status --data /data --plain
$DC exec node echofog-node v2 doctor --data /data
```

Detailed reasons of refused incoming sessions show with `ECHOFOG_LOG_LEVEL=debug` (then `$DC up -d`: `restart` does not re-read `.env`). The recovery
phrase is not written to the container log: it goes to a file in the volume.

## Where the keys are and how to keep them

Everything is in the volume `echofog-v2-data` (in the compose project `v2` it is `v2_echofog-v2-data`; `docker volume ls` gives the exact name):

| File in `/data` | What it is | Backup |
|---|---|---|
| `server-identity.json` | the node's identity (private key) | **required**, keep it off the server |
| `server.json` | node settings: roles, listeners | yes |
| `recovery-phrase.txt` | recovery phrase, written once | **copy it and delete the file** |
| `operator.token`, `operator.addr` | access to the operator API on loopback | not required (no identity in them) |

Back up the volume with the node stopped, so that the files agree:

```sh
$DC stop node
docker run --rm -v v2_echofog-v2-data:/data:ro -v "$PWD":/backup alpine tar czf /backup/echofog-node-backup.tgz -C /data .
$DC start node
```

The archive holds the node's private key: keep it as a secret, do not commit it or send it over open channels. Whoever
has `server-identity.json` or the phrase runs the node.

## Which address goes into the app

Without a cover the node has no public card: it serves those who have its link. Make an invitation:

```sh
$DC exec node echofog-node v2 invite create --data /data --access 30d
```

A link like `echofog://join?v=2&card=…` holds `ECHOFOG_ADVERTISE_ADDR` and the invitation port; it is opened in the
EchoFog app on another computer or phone. Pass it over a channel you trust. Check it first:
`$DC exec node echofog-node v2 link check 'echofog://join?…'`. With a cover, `v2 status --plain` prints the public
link (section 8 of the full guide).

## Update and roll back

```sh
git pull --ff-only
$DC pull
$DC up -d
```

The data stays in the volume. To update only by hand, pin the image by commit:
`ECHOFOG_IMAGE=ghcr.io/admiralcore/echofog-node:sha-<commit>`; to roll back, restore the previous tag and repeat
`pull` and `up -d`. **Do not roll a mailbox node back to a build older than the F/M split** (section 9 of the full
guide): an older build does not read the new queues. If `pull` answers "denied", the image in ghcr is not published
yet or is private: run `docker login ghcr.io` (a token with `read:packages`, typed when asked, not in the command).
