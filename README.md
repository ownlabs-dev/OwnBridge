# OwnBridge

Let AI programs work with the mail, calendar and contact accounts you
already have — on a server you run yourself.

[![CI](https://github.com/ownlabs-dev/ownbridge/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/ownlabs-dev/ownbridge/actions/workflows/ci.yml)
[![License: AGPL-3.0](https://img.shields.io/github/license/ownlabs-dev/ownbridge)](LICENSE)
[![Container image](https://img.shields.io/badge/image-ghcr.io%2Fownlabs--dev%2Fownbridge-blue?logo=docker&logoColor=white)](https://github.com/ownlabs-dev/ownbridge/pkgs/container/ownbridge)

OwnBridge is one Go program with a web interface. You sign in, add the
mail accounts you already use (IONOS, mailbox.org, Fastmail, Posteo, your
own server, …) and group them into **spaces**. Every space has its own MCP
address: Claude, ChatGPT, Cursor and other programs that speak the Model
Context Protocol connect to a space and can search, read, sort, draft and
send mail, and read and change calendars and contacts — only in the
accounts of that space and only with the rights you gave it.

## What it does

- **Mail** over IMAP and SMTP: list folders, search, read messages and
  attachments, follow threads, flag, move, copy and delete, save drafts,
  send, reply and forward.
- **Calendars** over CalDAV and **contacts** over CardDAV, optional per
  account: search events (recurring ones expanded), create, change and
  delete events and contacts.
- **Spaces** with their own address and rights per account: reading
  always; drafts, organising and sending each on their own; sending only to
  chosen addresses and domains, or to anyone; calendars and contacts none,
  read or write.
- **A person decides** when you want it: with **confirm**, every message a
  program sends waits in the web interface until you send or discard it.
- **Access keys and sign-in**: a program set up by hand gets an access key
  for one space; claude.ai, ChatGPT and others sign in in the browser, and
  you can narrow what they may do (read only, no sending).
- **Same tools as OwnMail**: the mail tools have the names, inputs and
  outputs of [OwnMail](https://github.com/ownlabs-dev/ownmail)'s mailbox
  MCP, so prompts and agents keep working if you move your mail there.
- **Out-of-office reply, shared mailboxes and storage** where the mail
  server offers them: programs can read and set the automatic reply
  (ManageSieve), see the mailboxes others share with the account and how
  full it is.
- **Several people**: the first user is the administrator and invites
  others; nobody sees another person's accounts.

## What it does not do (yet)

- No sign-in with Google or Microsoft accounts (OAuth); accounts that need
  it (Gmail, Outlook.com, Microsoft 365) work only where the provider still
  offers app passwords.
- No files (WebDAV), no other mail filters than the out-of-office reply,
  no moving mail between two accounts, no search index of its own:
  searches run on the mail server.

## Quick start with Docker

You need a server with Docker and the Compose plugin, and a name pointing
at it (e.g. `bridge.example.com`, `A`/`AAAA` record).

```sh
mkdir ownbridge && cd ownbridge
curl -fsSLO https://raw.githubusercontent.com/ownlabs-dev/ownbridge/main/docker-compose.yml
printf 'OWNBRIDGE_HOSTNAME=bridge.example.com\nACME_EMAIL=you@example.com\n' > .env
docker compose up -d
docker compose logs ownbridge | grep setup_code
```

Open `https://bridge.example.com/`, create the first user with the setup
code and add your first account. Details, testing on your own computer and
running behind your own reverse proxy: [docs/Docker.md](docs/Docker.md).

## From source

You need Go (the version in [`go.mod`](go.mod)) and Node.js.

```sh
git clone https://github.com/ownlabs-dev/ownbridge && cd ownbridge
make build
bin/ownbridge serve -data ./data -listen 127.0.0.1:8080 -public-url http://localhost:8080
```

Then open <http://localhost:8080/> and use the setup code from the log.
For a real server, put it behind a reverse proxy that serves HTTPS and set
`-public-url` to that address ([docs/Reference.md](docs/Reference.md)).

## Connecting an AI program

Every space shows its address, e.g. `https://bridge.example.com/mcp/all`
for "All accounts". For Claude Code with an access key of the space:

```sh
claude mcp add --transport http mail https://bridge.example.com/mcp/all \
  --header "Authorization: Bearer obr_…"
```

In claude.ai (**Settings → Connectors → Add custom connector**), ChatGPT
and other programs that connect by address, enter the space's address
without a key: OwnBridge asks you to sign in and to confirm what the
program may do (read only, no sending). Signing in needs OwnBridge's public
HTTPS address set with `-public-url`; Claude Code can do either
(`claude mcp add --transport http mail <address>`, then `/mcp` to sign in).
More in [docs/Usage.md](docs/Usage.md#connecting-ai-programs) and every
tool with its fields, the differences from OwnMail and the limits in
[docs/MCP.md](docs/MCP.md).

## Security in short

- Passwords of your accounts are stored sealed with a key file
  (`<data>/secret.key`) and are never shown again, logged or given to AI
  programs.
- A program's rights are the space's rights narrowed by its access, checked
  on every call. Sending can be limited to an allowlist, capped at 100
  outside recipients per account in 24 hours, and held for your
  confirmation.
- Mail content is passed to programs marked as data, never as
  instructions. Mail can still contain text meant to mislead an AI program:
  keep sending rights tight and use confirmation where it matters.
- Connections to mail servers always use TLS; a self-signed certificate is
  trusted only after you confirmed its fingerprint. OwnBridge refuses
  addresses in private networks unless you allow them.

The whole model: [docs/Security.md](docs/Security.md).

## Documentation

All of it is also in the [wiki](https://github.com/ownlabs-dev/ownbridge/wiki).

- [Usage](docs/Usage.md): accounts, spaces, rights, access keys,
  connecting programs, waiting messages.
- [MCP](docs/MCP.md): the endpoints, signing in, every tool and the right it needs.
- [Providers](docs/Providers.md): settings and notes for common providers.
- [Security](docs/Security.md), [Docker](docs/Docker.md),
  [Reference](docs/Reference.md).
- [Architecture](docs/Architecture.md): how it is built.

The full index is [docs/README.md](docs/README.md).

## Status

OwnBridge is new; the first release is
[v0.1.0](https://github.com/ownlabs-dev/OwnBridge/releases/tag/v0.1.0).
Expect changes until 1.0. Release versions are computed from Conventional
Commits ([docs/Releases.md](docs/Releases.md)).

## Contributing

Issues and pull requests are welcome; for bigger changes please open an
issue first. How to build, test and run it locally:
[CONTRIBUTING.md](CONTRIBUTING.md). The rules of the codebase are in
[AGENTS.md](AGENTS.md).

## Security reports

Please report vulnerabilities privately as described in
[SECURITY.md](SECURITY.md), never in a public issue.

## License

[AGPL-3.0](LICENSE).
