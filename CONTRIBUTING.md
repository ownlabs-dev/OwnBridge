# Contributing to OwnBridge

Thanks for wanting to help. A few things make it easier for everyone:

- **Open an issue first** for anything bigger than a small fix, so we can
  agree on the approach before you spend time on it. Changes to stored
  data (the tables in `internal/store/repos.go`, the purpose strings of
  sealed passwords) and to the names or fields of MCP tools always need a
  design discussion on an issue first.
- **Read [AGENTS.md](AGENTS.md)** and [docs/Architecture.md](docs/Architecture.md).
  AGENTS.md has the rules that are easy to break (where permissions are
  checked, what must never change, how untrusted input and secrets are
  handled), for people and AI coding agents alike. The web interface has
  its own in [web/AGENTS.md](web/AGENTS.md).
- **Conventional Commits** for every commit and the pull request title
  (`feat: …`, `fix: …`, `docs: …`); the `commits` check enforces it, and
  release versions are computed from them.
- **Docs in the same pull request:** update the page in [`docs/`](docs/README.md)
  that describes the behaviour you change (the
  [wiki](https://github.com/ownlabs-dev/ownbridge/wiki) is copied from it
  after the merge; don't edit the wiki itself), and the matching concept in
  [`.okf/`](.okf/index.md) when a rule, a decision or how a subsystem works
  changes (see [AGENTS.md](AGENTS.md#project-knowledge-okf)).
- **Text in the interface** says what something does for the person, not
  which technology is behind it.
- **Provider notes** in [docs/Providers.md](docs/Providers.md) are welcome:
  say which settings you tried and that they worked, and remove
  "unverified" only for what you tested yourself.
- Security problems go through [SECURITY.md](SECURITY.md), never a public
  issue.

## Build and test

You need Go (the version in [`go.mod`](go.mod)) and Node.js for the web
interface.

```sh
make test                      # go vet + go test
go test -race ./...            # what CI runs
cd web && npm ci && npm run lint && npm test -- --run && npm run i18n:check && npm run build
make build                     # web build, then bin/ownbridge with the web interface built in
uv run .claude/skills/okf-validate/scripts/okf_validate.py .okf --strict  # the .okf bundle (Python 3.11+, uv)
scripts/ci-changes_test.sh && scripts/commit-type_test.sh && scripts/next-version_test.sh && scripts/wiki_test.sh  # the CI, release and wiki scripts
```

`make build` builds the web interface into `internal/webui/dist` and then
`bin/ownbridge` with the `webui` build tag, which embeds it. A plain
`go build ./cmd/ownbridge` leaves the web interface out.

The remote side is tested without the internet: IMAP against go-imap's
in-memory server, SMTP against a go-smtp server, CalDAV and CardDAV against
go-webdav's server in `httptest`. A test that needs a real provider is
never part of `go test ./...`.

### End-to-end test

`scripts/e2e.sh` runs OwnBridge against real mail servers and drives it
with a real MCP client (the Go tests in `internal/e2e`, build tag `e2e`):

```sh
OWNMAIL_BIN=/path/to/ownmail scripts/e2e.sh
```

It builds OwnBridge with the web interface (or takes `OWNBRIDGE_BIN`),
starts a local [OwnMail](https://github.com/ownlabs-dev/ownmail) with
IMAP, submission and ManageSieve on free ports of 127.0.0.1, and runs:

- `TestEndToEnd`: setup, an account with a self-signed certificate,
  spaces, access keys, every mail, calendar and contact tool, confirm, and
  OAuth.
- `TestOutOfOfficeOwnMail`: the out-of-office server found by the
  connection test, the tools and the rights they need, the reply turned on
  through MCP and really sent by OwnMail when bob writes to alice, turned
  off again, and a script written in another program left alone.
- `TestDovecotSharedQuotaOutOfOffice`: with Docker running, its own Dovecot
  container (`dovecot/dovecot:2.4.5` with
  `internal/remote/imap/testdata/dovecot/dovecot.conf`, removed afterwards)
  for shared mailboxes, quota and the out-of-office reply over ManageSieve.
  Dovecot has no sending server there; the account's outgoing server is a
  closed port, which only the connection test reports. Skipped without
  Docker or with `E2E_DOVECOT=0`.

- `TestJMAPOwnMail`: a JMAP account at the same OwnMail (its web address,
  behind a TLS proxy the test starts), through the JMAP driver: connection
  test and pin, search, read, flags, folders, copy, move, delete, drafts,
  sending to bob and its arrival, reply, forward, one search across all
  folders with a cursor, and the out-of-office reply. `E2E_OWNMAIL_JMAP=0`
  skips it.
- `TestJMAPStalwart`: the same against Stalwart (`stalwartlabs/stalwart:v1.2.4`
  in Docker, started and removed by `scripts/stalwart-test.sh`), plus
  quota in `list_mailboxes`. Only with `E2E_STALWART=1`:

  ```sh
  E2E_STALWART=1 OWNMAIL_BIN=/path/to/ownmail scripts/e2e.sh
  ```

`E2E_RUN` picks tests (`go test -run`), `E2E_KEEP=1` keeps the data
directories and logs. The ManageSieve client and the IMAP shared-mailbox
code have their own tests against real servers
(`go test -tags e2e ./internal/remote/sieve/ ./internal/remote/imap/`; see
the comments at the top of their e2e test files).

## Run it locally

```sh
make build
bin/ownbridge serve -data /tmp/ownbridge-data -listen 127.0.0.1:8080 \
  -public-url http://localhost:8080 -allow-private-hosts
```

Open <http://localhost:8080/> and create the first user with the setup code
from the log (`setup_code=…`). `-allow-private-hosts` lets OwnBridge
connect to a mail server on your own computer or network, e.g. a local
OwnMail with a self-signed certificate (confirm its fingerprint in the
connection test). Leave it off for anything else. All flags and paths:
[docs/Reference.md](docs/Reference.md).

Try the MCP side with a real client, for example Claude Code with an access
key of a space:

```sh
claude mcp add --transport http bridge http://localhost:8080/mcp/all \
  --header "Authorization: Bearer obr_…"
```

For changes to the web interface, click through the flow in a browser, in
light and dark, on a desktop width and at 375 px.

## Pull requests

- `main` is protected: pull requests only, merged with a merge commit.
- Fill in the pull request template; say what you tested end to end and
  what you could not test.
- Releases are made by the maintainer with the `release` workflow.

By contributing you agree that your contribution is licensed under the
[AGPL-3.0](LICENSE), like the rest of OwnBridge.
