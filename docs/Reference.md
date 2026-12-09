# Reference: commands, flags and paths

What `ownbridge` accepts on the command line, what it answers on its port,
and where it keeps its data. How to run it is in [Docker.md](Docker.md); a
quick start on your own computer is in
[CONTRIBUTING.md](../CONTRIBUTING.md#run-it-locally).

## Commands

| Command | What |
|---------|------|
| `ownbridge serve` | the web interface, its API and the MCP endpoints, in one process (below) |
| `ownbridge version` | the version: `ownbridge 0.1.0` for a release, `ownbridge edge-<commit>` for the `edge` image, `ownbridge dev` for a build from source |
| `ownbridge admin reset-password [-data DIR] <email>` | a new password for a user ([below](#lost-password)); `-data` (`OWNBRIDGE_DATA`) as for `serve` |

Every command prints its own flags with `-h`.

## Flags of `ownbridge serve`

Every flag can also be set in the environment as `OWNBRIDGE_<NAME>`, with
dashes as underscores; a flag on the command line wins.

| Flag | Environment | Default | |
|------|-------------|---------|---|
| `-data` | `OWNBRIDGE_DATA` | `/var/lib/ownbridge` (the image sets `/data`) | the data directory ([below](#data-directory)) |
| `-listen` | `OWNBRIDGE_LISTEN` | `:8080` | address of the one HTTP listener: web interface, API, MCP, OAuth. Plain HTTP, meant to sit behind a reverse proxy that serves HTTPS |
| `-public-url` | `OWNBRIDGE_PUBLIC_URL` | | the address people and programs use, e.g. `https://bridge.example.com`. Spaces' MCP addresses, OAuth metadata and the `resource` tokens are bound to are built from it. **Needed for OAuth**: without it, `/oauth/…` and `/.well-known/…` answer `404`, programs can connect only with access keys, and the web interface shows MCP addresses without the host (a warning is logged at start). After changing it, programs connected by signing in must connect again. `http://` is accepted for tests on your own computer; then the session cookie is not marked secure |
| `-allow-private-hosts` | `OWNBRIDGE_ALLOW_PRIVATE_HOSTS` | off | allow connections to mail, calendar and contact servers on loopback, private and other non-public addresses, e.g. a server in your own network ([Security.md](Security.md#which-servers-ownbridge-connects-to)) |
| `-trusted-proxies` | `OWNBRIDGE_TRUSTED_PROXIES` | | addresses or CIDRs, comma-separated, whose `X-Forwarded-For` and `X-Forwarded-Proto` are believed ([below](#behind-a-reverse-proxy)) |
| `-log-format` | `OWNBRIDGE_LOG_FORMAT` | `text` | `text` or `json` (one JSON object per line, for log collectors) |

Boolean flags take `true`/`false` in the environment
(`OWNBRIDGE_ALLOW_PRIVATE_HOSTS=true`).

## Paths

What `serve` answers on `-listen`:

| Path | What |
|------|------|
| `/` | the web interface |
| `/api/…` | the web interface's JSON API (session cookie; changing requests also need the header `X-Ownbridge-Request: 1`) |
| `/api/auth/…` | signing in and out |
| `/mcp/{slug}`, `/mcp/a/{slug}` | a space's MCP endpoint ([MCP.md](MCP.md#endpoints)) |
| `/mcp` | MCP with an access key in the header |
| `/oauth/authorize`, `/oauth/token`, `/oauth/revoke`, `/oauth/register`, `/oauth/consent` | OAuth for MCP programs: sign-in with PKCE, tokens, revoking, dynamic registration, the way to the consent page ([MCP.md](MCP.md#signing-in-oauth)); only with `-public-url` |
| `/.well-known/oauth-protected-resource/mcp/{slug}`, `/.well-known/oauth-protected-resource/mcp/a/{slug}` | a space's protected-resource metadata (RFC 9728); only with `-public-url` |
| `/.well-known/oauth-authorization-server` | the authorization server's metadata (RFC 8414); only with `-public-url` |
| `/healthz` | health check: `200` when the database answers, without signing in; the container's health check uses it |
| `/api/setup` | `GET` answers `{"needed": true|false}` without signing in: whether the first user still has to be created |

## Data directory

| Path | What |
|------|------|
| `<data>/ownbridge.db` | SQLite: users, accounts, spaces, rights, accesses, waiting messages, activity, sign-in data |
| `<data>/secret.key` | the master key: it seals each user's own key, which seals that user's passwords and waiting messages. Created at the first start. **Losing it means entering every account password again**; waiting messages are lost |

Keep the directory readable only by the user OwnBridge runs as (the image
and the systemd unit create it with mode 0700).

### Setup code

At the first start, while no user exists, OwnBridge prints a one-time code
to its log (`setup_code=…`). It is needed to create the first user and is
useless afterwards. It is the only secret ever written to the log.

### Backups

Back up **both** files, together:

- **Stopped:** stop OwnBridge and copy the data directory.
- **Running:** copy the database with SQLite's backup (a plain copy of a
  database in use can be broken), then the key file:

  ```sh
  sqlite3 /var/lib/ownbridge/ownbridge.db ".backup '/backup/ownbridge.db'"
  cp /var/lib/ownbridge/secret.key /backup/secret.key
  ```

  With Docker, `docker compose stop ownbridge`, copy the volume's files,
  `docker compose start ownbridge` is the simplest way (the image has no
  `sqlite3`).

Store the key file as carefully as the passwords themselves: together with
the database it opens every stored account password. To restore, put both
files back into an empty data directory before starting OwnBridge.

## Behind a reverse proxy

OwnBridge serves plain HTTP. In front of it, a reverse proxy serves HTTPS
for the public name and forwards everything to `-listen`, setting
`X-Forwarded-For` and `X-Forwarded-Proto`.

Set `-trusted-proxies` to the address the proxy's requests come from as
OwnBridge sees them. Only then does OwnBridge believe these headers: the
visitor's address (sign-in limits count per visitor) and that the request
came over HTTPS (the session cookie is marked secure). Without it, every
visitor looks like the proxy. The compose file sets it to Caddy's fixed
address; the systemd unit to `127.0.0.1/32,::1/128`.

Set `-public-url` to the address with `https://`.

## Lost password

On the server, as the user OwnBridge runs as:

```sh
ownbridge admin reset-password -data /var/lib/ownbridge you@example.com
docker compose exec ownbridge ownbridge admin reset-password you@example.com   # Docker
```

It prints a new password for that user. Signed-in sessions of the user end.
