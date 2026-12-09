# OwnBridge with Docker

OwnBridge is one container with one port (8080, plain HTTP). The compose
file [`docker-compose.yml`](../docker-compose.yml) puts Caddy in front of
it, which gets a certificate from Let's Encrypt and serves OwnBridge over
HTTPS. The image is `ghcr.io/ownlabs-dev/ownbridge` for `linux/amd64` and
`linux/arm64`.

## Before you start

- A server with Docker and the Compose plugin.
- A name for OwnBridge, e.g. `bridge.example.com`, whose `A` (and `AAAA`)
  record points at the server.
- Ports 80 and 443 open from the internet (80 only for the certificate and
  the redirect to HTTPS).
- OwnBridge connects out to your mail providers (IMAP 993/143, SMTP
  465/587, HTTPS 443 for calendars and contacts); outgoing connections
  must not be blocked.

## Start

```sh
mkdir ownbridge && cd ownbridge
curl -fsSLO https://raw.githubusercontent.com/ownlabs-dev/ownbridge/main/docker-compose.yml
printf 'OWNBRIDGE_HOSTNAME=bridge.example.com\nACME_EMAIL=you@example.com\n' > .env
docker compose up -d
```

Keep `.env` next to the compose file, so later `docker compose` commands
find it. The settings it reads:

| Variable | |
|----------|---|
| `OWNBRIDGE_HOSTNAME` | the name (required); also sets `OWNBRIDGE_PUBLIC_URL` to `https://<name>` |
| `ACME_EMAIL` | e-mail address for Let's Encrypt (optional, recommended) |
| `CADDY_TLS` | `acme` (default) or `internal` for a local, self-signed certificate (tests only) |
| `OWNBRIDGE_ALLOW_PRIVATE_HOSTS` | `true` to allow mail servers on private addresses ([Security.md](Security.md#which-servers-ownbridge-connects-to)) |
| `OWNBRIDGE_LOG_FORMAT` | `text` (default) or `json` |
| `OWNBRIDGE_IMAGE` | another image or tag, e.g. `ghcr.io/ownlabs-dev/ownbridge:0.1.0` |

All flags and their environment names are in
[Reference.md](Reference.md#flags-of-ownbridge-serve).

### The setup code

```sh
docker compose logs ownbridge | grep setup_code
```

Open `https://bridge.example.com/`, enter the code, your email address and
a password. Then add your first account ([Usage.md](Usage.md#adding-an-account)).

## How the containers are set up

- **ownbridge** runs as an unprivileged user (uid 10001) without any
  capability, with a read-only file system except its data volume
  `ownbridge-data` (`/data`) and a small `/tmp`. Port 8080 is reachable
  only on the compose network.
- **caddy** serves `OWNBRIDGE_HOSTNAME` on 443, redirects 80 to it, and
  sends everything to OwnBridge. It has the fixed address `10.255.26.2`,
  the only one OwnBridge believes forwarded headers from
  (`OWNBRIDGE_TRUSTED_PROXIES`). If the network `10.255.26.0/28` clashes
  with one on your server, change it in the compose file in all three
  places.

## Testing on your own computer

```sh
printf 'OWNBRIDGE_HOSTNAME=bridge.localhost\nCADDY_TLS=internal\n' > .env
docker compose up -d
```

Open `https://bridge.localhost/` and accept the browser's warning (Caddy's
local authority). To try OwnBridge against a mail server on your own
computer or network, add `OWNBRIDGE_ALLOW_PRIVATE_HOSTS=true`.

## Behind your own reverse proxy

When the server already has a reverse proxy for 80 and 443, run only the
OwnBridge container:

```sh
docker run -d --name ownbridge --restart unless-stopped -v ownbridge-data:/data \
  -e OWNBRIDGE_PUBLIC_URL=https://bridge.example.com \
  -e OWNBRIDGE_TRUSTED_PROXIES=172.17.0.1 \
  -p 127.0.0.1:8080:8080 \
  ghcr.io/ownlabs-dev/ownbridge:latest
docker logs ownbridge 2>&1 | grep setup_code
```

The proxy serves HTTPS for the name and forwards everything to port 8080
with `X-Forwarded-For` and `X-Forwarded-Proto`. `OWNBRIDGE_TRUSTED_PROXIES`
is the address its requests come from as OwnBridge sees them: with 8080
published on `127.0.0.1` and a proxy on the host, the Docker bridge's
gateway (`172.17.0.1` on the default bridge, see
`docker network inspect bridge`). For a proxy in a container, put both on
one network and name the proxy's address. A Caddyfile for this:

```
bridge.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

MCP answers are plain JSON (no event streams), so no special proxy
settings for streaming are needed.

## Without Docker

OwnBridge is one binary. On a server without containers, run it as a
systemd service with [`deploy/ownbridge.service`](../deploy/ownbridge.service)
behind a reverse proxy:

```sh
useradd --system --home-dir /var/lib/ownbridge --shell /usr/sbin/nologin ownbridge
install -m 0755 ownbridge /usr/local/bin/ownbridge
install -m 0644 deploy/ownbridge.service /etc/systemd/system/ownbridge.service
install -d -m 0750 /etc/ownbridge
printf 'OWNBRIDGE_PUBLIC_URL=https://bridge.example.com\n' > /etc/ownbridge/ownbridge.env
systemctl daemon-reload && systemctl enable --now ownbridge
journalctl -u ownbridge | grep setup_code
```

The unit keeps data in `/var/lib/ownbridge`, listens on `127.0.0.1:8080`,
trusts a proxy on the same server, and runs without any capability. The
binary comes from `make build` or out of the image
(`docker create --name x ghcr.io/ownlabs-dev/ownbridge && docker cp x:/usr/local/bin/ownbridge . && docker rm x`).

## Data, updates, backups

- **Data** is in the volume `ownbridge-data`: `ownbridge.db` and
  `secret.key`. Without the key file, every account password must be
  entered again.
- **Backups**: stop the container, copy both files, start it again; or see
  [Reference.md](Reference.md#backups) for a backup while it runs.
- **Updates**: `docker compose pull && docker compose up -d`. `latest`
  follows the releases; pin `X.Y.Z` with `OWNBRIDGE_IMAGE` to move on
  purpose. `edge` is the newest state of `main`, for testing only. Read the
  release notes before you update.
- **Version**: `docker compose exec ownbridge ownbridge version`.
