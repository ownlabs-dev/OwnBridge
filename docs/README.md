# Documentation

New here? The [README](../README.md) has what OwnBridge is and a quick
start.

## Running OwnBridge

- [Docker.md](Docker.md): Docker Compose with
  [`../docker-compose.yml`](../docker-compose.yml) (OwnBridge with Caddy
  for HTTPS), testing on your own computer, behind your own reverse proxy,
  and without Docker (systemd, [`../deploy/`](../deploy/)).
- [Reference.md](Reference.md): the commands, every flag of `ownbridge
  serve` and its environment name, the paths it answers, the data
  directory and backups, a lost password.

## Using OwnBridge

- [Usage.md](Usage.md): the first user, accounts, spaces, rights, access
  keys, connecting AI programs (Claude Code, claude.ai, ChatGPT, …),
  waiting messages, users.
- [MCP.md](MCP.md): the MCP endpoints, signing in from programs, and
  every tool with the right it needs.
- [Providers.md](Providers.md): server settings and notes for IONOS,
  mailbox.org, Fastmail, Posteo, GMX, WEB.DE, Strato and your own server.
- [Security.md](Security.md): how passwords are kept, rights, the
  allowlist, confirmation, limits, which servers OwnBridge connects to,
  certificates, and what is logged.

## How it is built

- [Architecture.md](Architecture.md): the packages, vocabulary, rights,
  data model, secrets, remote connections, limits and the web API.
- [`../.okf/`](../.okf/index.md): project knowledge for maintainers
  (vocabulary, conventions, decisions).

## Taking part

- [CONTRIBUTING.md](../CONTRIBUTING.md): building, testing, running it
  locally, pull requests.
- [SECURITY.md](../SECURITY.md): reporting a vulnerability.
