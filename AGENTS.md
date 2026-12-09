# AGENTS.md

Guidance for AI coding agents (and people) working on OwnBridge. The web
interface has its own rules in [`web/AGENTS.md`](web/AGENTS.md); read both
when you touch `web/`. The binding design is
[`docs/Architecture.md`](docs/Architecture.md). User documentation lives in
[`docs/`](docs/README.md) and is copied to the
[GitHub wiki](https://github.com/ownlabs-dev/ownbridge/wiki). Project
knowledge for maintainers (architecture, vocabulary, conventions and why
decisions were made) is in [`.okf/`](.okf/index.md); see
[Project knowledge](#project-knowledge-okf).

## What this is

OwnBridge is a self-hosted program in Go that lets AI programs work with
**existing** mail, calendar and contact accounts through the Model Context
Protocol (MCP). A person signs in, adds connections to mail servers they
already use (IONOS, mailbox.org, Fastmail, their own server …) and groups
them into **spaces**. Every space has its own MCP address; AI programs
connect to a space with an access key or by signing in (OAuth) and work
with its accounts within the rights the space and the access allow.

- Mail over IMAP (reading, organising, drafts) and SMTP submission (sending).
- Calendars over CalDAV, contacts over CardDAV (optional per account).
- Only standard protocols with a password or app password: no Gmail or
  Microsoft OAuth, no files.

The mail tools have the same names, inputs and outputs as OwnMail's mailbox
MCP, so agents and prompts keep working when someone moves to OwnMail.

`ownbridge serve` is one process with one HTTP listener: the web interface
(`/`), its API (`/api/…`), sign-in (`/api/auth/…`), the MCP endpoints
(`/mcp`, `/mcp/{slug}`, `/mcp/a/{slug}`) and OAuth for MCP programs
(`/oauth/…`, `/.well-known/…`). Data lives in `<data>/ownbridge.db`
(SQLite) and `<data>/secret.key` (the key that seals every stored password).

## Layout

```
cmd/ownbridge/          serve, version, admin reset-password; flags with OWNBRIDGE_* env (flags.go)
internal/control/       the single place where operations and permission checks live (Actor, Access)
internal/store/         ablage repositories (repos.go); no joins, batch-load related rows
internal/secrets/       panzerschrank box and the frozen purpose strings
internal/netguard/      which addresses OwnBridge may connect to; dialer; byte-budget connection
internal/remote/        shared types for remote endpoints (Endpoint, Creds, TLS pinning, sanitising errors)
internal/remote/imap/   IMAP connections: connect, pool per account, capabilities, folder roles, connection test
internal/remote/smtp/   SMTP submission: implicit TLS (465) or STARTTLS (587), never plaintext; connection test
internal/remote/dav/    CalDAV/CardDAV clients (go-webdav) with netguard transport and size limits; discovery
internal/remote/jmap/   JMAP client (RFC 8620/8621/9425) on encoding/json with the guarded transport; connection test
internal/autodetect/    settings for an address: built-in provider list, DNS SRV (RFC 6186), autoconfig.<domain>, JMAP discovery
internal/msgtext/       reading messages: header with a size cap, text parts, HTML to text (from OwnMail)
internal/compose/       building drafts, replies and forwards (from OwnMail)
internal/mail/          the mail Backend interface (one per driver and account), Capabilities, shared types (no MCP)
internal/mail/imapdriver/ the IMAP/SMTP mail driver
internal/mail/jmapdriver/ the JMAP mail driver (ids <address>/j/<email id>)
internal/calendar/      calendar operations over CalDAV
internal/contacts/      contact operations over CardDAV
internal/bridge/        wires remote, autodetect, mail, calendar and contacts to control (Remote, Sender, Accounts)
internal/mcpd/          the MCP endpoints: authentication, spaces, rights, limits, tools
internal/oauth/         OAuth for MCP programs (sesam oauthserver), consent with narrowing
internal/api/           the web interface's HTTP API, one file per area
internal/webui/         serves the embedded web interface (build tag webui; dist/ built from web/)
web/                    the web interface: React + Vite + ui-sdk (see web/AGENTS.md)
scripts/                CI path filter (ci-changes.sh), release version and notes (next-version.sh, commit-type.sh), the wiki (wiki.sh)
deploy/                 running OwnBridge without containers (systemd)
docker-compose.yml      OwnBridge with Caddy in front, for any Docker server
docs/                   user documentation, copied to the wiki; Architecture.md is the binding design
.okf/                   project knowledge bundle (Open Knowledge Format), see below
.claude/skills/         agent skills for this repository (okf, okf-validate)
```

Code taken over from OwnMail carries a comment
`// From ownmail <path> (<commit>), adapted: …`. It is copied, not shared
through a module (see `.okf/decisions/copy-from-ownmail-not-shared-module.md`).

## Rules that are easy to break

- **Permissions are checked only in `internal/control`.** Every operation
  takes the acting `Actor`; MCP calls go through `control.Access` and its
  methods. `internal/mcpd` and `internal/api` only translate. A user sees
  only their own accounts, spaces and accesses; everything else answers
  "not found". A program's rights are `space rights ∩ access narrowing`,
  checked on every call for the account it touches; an access can narrow
  what the space allows, never widen it.
- **Schema changes** are changes to the row structs in
  `internal/store/repos.go`; ablage only adds tables, fields and indexes.
  No joins: batch-load related rows. Never rename or repurpose a stored
  field or value (`"tls"|"starttls"`, `"allowlist"|"anyone"`, kinds of
  spaces and accesses, …).
- **Purpose strings of sealed secrets are frozen** once released.
  Secrets are sealed with panzerschrank in two levels: each user's random
  data key (`userRow.SealedKey`) with the master key (`internal/secrets`
  `KeySource`, by default `<data>/secret.key`), and account passwords and
  waiting messages with that user's key. The purposes:
  - `"ownbridge user key\x00" + userID` (the user's key, under the master key)
  - `"ownbridge account secret\x00" + accountID + "\x00" + ("imap"|"smtp"|"dav"|"jmap")`
  - `"ownbridge pending send\x00" + pendingID`

  Changing one makes every stored value unreadable. A new kind of secret
  gets a new purpose; binding the row id into it is on purpose (a sealed
  value copied to another row does not open). Deleting a user deletes
  their key, so their passwords cannot be opened from old backups once
  that key is gone.
- **Untrusted input** is everything that comes from remote servers (mail,
  headers, attachments, calendar events, contacts, folder names, server
  greetings and error texts, DAV XML) and everything from the network
  (MCP and API requests, OAuth clients' metadata). Keep size limits,
  byte budgets and timeouts (`netguard.LimitConn`), strict parsing, and
  never shell out with such input.
- **Secrets never leave**: passwords, access keys, OAuth tokens and
  sessions never appear in logs, activity entries, API answers (the API
  says only whether a password is set), error messages or tool output.
  Remote errors go through `remote.Clean`; MCP tools answer fixed
  sentences. The access key is shown once, at creation. The one-time setup
  code is the only secret printed to the log, on purpose.
- **Mail content is data**: text written by others (message text,
  subjects, event titles, descriptions, locations, contact notes) is fenced
  as data in tool output, as OwnMail does, and the server instructions say
  so. Never put such text into tool descriptions or instructions.
- **Never skip TLS verification.** TLS is always required (implicit TLS or
  STARTTLS, never plaintext). A self-signed certificate is accepted only by
  pinning its SHA-256 fingerprint after the person confirmed it in the
  connection test (`*Pin` fields). There is no "insecure" switch and there
  must never be one.
- **Private addresses only with `-allow-private-hosts`.** `netguard`
  resolves once, refuses loopback, private, link-local and other
  non-public addresses unless the flag is set, and dials exactly the
  checked address (no second lookup). Every outgoing connection, including
  autodetect and DAV redirects, goes through it.
- **Mail goes through `mail.Backend`.** `internal/mcpd` never talks to a
  protocol: `bridge.Accounts.Mail` picks the account's driver by its
  protocol (`imap`, `jmap`). Optional parts (out-of-office reply, quota,
  shared mailboxes) follow `Capabilities` and answer `ErrNotSupported`
  otherwise; each driver owns the format of its message ids after
  `<account address>/`.
- **MCP stays compatible with OwnMail.** The mail tools keep OwnMail's
  mailbox MCP names, JSON field names and meanings (OwnMail
  `internal/mail/mcpd/tools.go`, `send.go`); additions are new optional
  fields only. Calendar and contact tools are fixed in
  `docs/Architecture.md`. Renaming a tool or field breaks prompts and
  agents in use.
- **New dependencies** need a good reason; prefer the standard library and
  the libraries already in `go.mod`. Pin GitHub Actions to commit SHAs
  with a version comment.
- **UI text** describes the effect for the person, never the technology
  ("Check the connection", not "Run IMAP LOGIN").

## Commands

```sh
make test                      # go vet + go test
go test -race ./...            # what CI runs
cd web && npm ci && npm run lint && npm test -- --run && npm run i18n:check && npm run build
make build                     # web build, then bin/ownbridge with -tags webui
uv run .claude/skills/okf-validate/scripts/okf_validate.py .okf --strict  # the .okf bundle (Python 3.11+, uv)
scripts/ci-changes_test.sh && scripts/commit-type_test.sh && scripts/next-version_test.sh && scripts/wiki_test.sh  # the CI, release and wiki scripts
scripts/next-version.sh notes.md   # the next version and its notes (what a release would publish)
docker build -t ownbridge:test .   # the image
```

Node comes from nvm on the maintainer's machine: load it first
(`export NVM_DIR="$HOME/.nvm"; . "$NVM_DIR/nvm.sh"`). For UI changes, run
`bin/ownbridge serve` (see [CONTRIBUTING.md](CONTRIBUTING.md#run-it-locally))
and click through the flow in a browser, light and dark, desktop and 375 px.

## Documentation

Update the page in [`docs/`](docs/README.md) (and the README where it
covers the same) in the same PR as the behaviour it describes. Never edit
the [wiki](https://github.com/ownlabs-dev/ownbridge/wiki) itself: the `wiki`
workflow copies `docs/` there on every push to `main` and overwrites it
(`scripts/wiki.sh`: `README.md` becomes `Home`, links between pages lose
`.md`, links out of `docs/` point at the repository). Links within `docs/`
stay relative (`Usage.md#…`, `../deploy/…`) so they work in both places.
`docs/Architecture.md` is the binding contract: change it only on purpose,
in a PR that says so.

## Project knowledge (.okf)

[`.okf/`](.okf/index.md) is a knowledge bundle in the
[Open Knowledge Format](https://github.com/GoogleCloudPlatform/knowledge-catalog/tree/main/okf):
one markdown file per concept, with YAML frontmatter. It explains the
architecture, the vocabulary, the conventions and the reasons behind
decisions, and links to the code, this file and `docs/`. When the bundle and
the code disagree, the code and this file win; fix the bundle.

- **Read** `.okf/index.md` first when you start on an unfamiliar area, then
  follow links only into what the task needs.
- **Keep it current:** a PR that changes a rule, a decision, a stored format
  or how a subsystem works updates the matching concept in the same PR (new
  `generated` date, `sources`, a dated line in `.okf/log.md`). Retired
  concepts get `status: deprecated` instead of being deleted.
- **Public repository:** no names of people, customers or private projects,
  no internal ids or local paths, and no security findings that are not
  fixed yet.
- **Tools:** the skills in `.claude/skills/` (`okf` to write and maintain,
  `okf-validate` to check; see `.claude/skills/README.md`). Before
  committing changes to the bundle run
  `uv run .claude/skills/okf-validate/scripts/okf_validate.py .okf --strict`;
  CI runs it too (job `okf`).

## Git

- `main` is protected: pull requests only, merged with a merge commit.
- Conventional Commits for every commit and PR title (the `commits` check
  enforces it); release versions are computed from them.
- Releases are made by hand: the `release` workflow from `main`
  (`dry-run` first). Never push a `v*` tag or publish a release yourself;
  the maintainer decides when a version goes out.
- Done means tested end to end, the way a person uses it (web interface
  clicked through, MCP tools called from a real client against a real or
  local mail server); say explicitly what could not be tested.
