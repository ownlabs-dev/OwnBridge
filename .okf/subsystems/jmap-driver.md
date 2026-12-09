---
type: Subsystem
title: JMAP mail driver
description: internal/mail/jmapdriver - the second mail.Backend, over JMAP (RFC 8620/8621/9425) with internal/remote/jmap, giving the same tools and outputs as the IMAP driver.
tags: [mail, jmap, driver, mcp]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-10T01:00:00Z }
sources:
  - id: docs-mcp
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/MCP.md
    title: docs/MCP.md, Accounts over JMAP
  - id: docs-usage
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Usage.md
    title: docs/Usage.md, Modern mail access (JMAP)
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Mail goes through mail.Backend
---

# Where it sits

`internal/mcpd` talks to `mail.Backend` only; `bridge.Accounts.Mail` picks
the driver by the account's protocol (`imap` or `jmap`). An account with
protocol `jmap` has a JMAP session address (`Account.JMAPURL`) and signs in
with the IMAP user name and its JMAP password (or the IMAP one).
`jmapdriver.Service` keeps one signed-in `jmap.Client` per account in
memory, replaced when address, user, secret or pin change and dropped by
`control.OnAccountChanged`.[^agents]

`bridge.TestJMAP` is the connection test (`jmap.Check`): it reports the
capabilities stored with the account (vacation response, quota, submission
identities, and one search across all folders). The session's other mail
accounts (shared mailboxes) are not offered: their folders cannot be
reached through the account yet, so `Mailboxes` answers `ErrNotSupported`
and `Capabilities` never has `Shared`, also for accounts stored with it. `bridge.DiscoverJMAP` finds the session address for the address
lookup: the built-in provider list (Fastmail), else
`https://<domain>/.well-known/jmap` without credentials. Providers that take
only API tokens (`autodetect.JMAPBearer`: `api.fastmail.com`, `fmu1-`
tokens) sign in with Bearer, every other with Basic. The address lookup
says so (`jmap_token`, `autodetect.JMAPTokenOnly`, with the provider's
page for tokens in `jmap_token_url`), and the add-account form then asks
for the token itself instead of reusing the IMAP app password. The account
keeps that (`accountRow.JMAPToken`, `jmap.token` in the API), so its page
asks for the token too.

# Same tools, same outputs

* Messages are read from their raw blob with `msgtext` and replies and
  forwards are built with `compose`, so text, attachments and their
  numbering are those of the IMAP driver.
* Folders are mailboxes joined by `parentId` into names with `/`; the
  inbox is `INBOX`; roles and the account's folder overrides as in IMAP.
* Errors map to the same `mail` errors (`SetError` types, method errors,
  `remote.Error` as `ErrUnavailable`).

# What is different

* Ids are `<account address>/j/<Email id>` ([Message ids](/concepts/message-ids.md));
  JMAP keeps them on move and rename.
* Search is one `Email/query` sorted by `receivedAt` across all folders;
  the cursor carries the last id (anchor) and the position.
* Copy imports the Email's own blob again (`Email/import`): a separate
  message, as with IMAP. `Email/copy` is only for other accounts.
* Sending imports the message into Drafts and submits it with the checked
  envelope; `onSuccessUpdateEmail` moves it to Sent. No sent-copy
  heuristic; `SentCopy: off` destroys the copy afterwards. A server
  without identities gets one for the sender.
* The out-of-office reply is the VacationResponse, written as whole UTC
  days (OwnMail keeps only days); `days` other than 7 is refused.
* Lists from the server (a Thread's `emailIds`, `/set` results, `/get`
  answers) are read with sets and bounded before any work (at most
  10 × `mail.MaxThread` ids of a Thread, ten times what was asked of a
  `/set` result), so a server cannot make them quadratic.
* Renaming to another level is checked afterwards: OwnMail ignores a new
  `parentId`, which is reported instead of claimed done.[^docs-mcp]

# Tests

Unit tests (ids and cursors with fuzzing, folder tree, filters,
vacation mapping, quota, errors) and `internal/e2e/jmap_test.go`: the real
MCP client against Stalwart in Docker (`E2E_STALWART=1 scripts/e2e.sh`) and
OwnMail's JMAP, each behind a TLS proxy the test starts.[^docs-usage]

[^docs-mcp]: docs/MCP.md, Accounts over JMAP
[^docs-usage]: docs/Usage.md, Modern mail access (JMAP)
[^agents]: AGENTS.md, Mail goes through mail.Backend
