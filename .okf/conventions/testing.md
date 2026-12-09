---
type: Convention
title: Testing and "done means tested"
description: What runs before a change counts as done, what CI runs, and how the remote side is tested without the internet.
tags: [testing, ci, process]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T23:30:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Testing
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Commands and Git
---

# Unit tests

* Per package. IMAP against go-imap's `imapmemserver`, SMTP against a
  go-smtp server, CalDAV/CardDAV against go-webdav's server in
  `httptest`. No test in `go test ./...` reaches the internet.
* Fuzz tests for ids, cursors, MIME, iCalendar, vCard and DAV XML.
* Secret tests: a known password never appears in logs, API answers, tool
  errors or activity.[^architecture]

# End to end

`scripts/e2e.sh`: a local OwnMail as the remote server (IMAP, submission,
ManageSieve), OwnBridge with `-allow-private-hosts` and pinned
certificates, a real MCP client (go-sdk) through OAuth and access keys
(`internal/e2e`, build tag `e2e`). It covers every tool, the
out-of-office reply really sent by OwnMail, and, with Docker, a Dovecot
container for shared mailboxes, quota and ManageSieve (see
CONTRIBUTING.md).

Done means tested the way a person uses it: the web interface clicked
through (light and dark, desktop and 375 px), MCP tools called from a real
client against a real or local mail server. What could not be tested is
said explicitly in the pull request.[^agents]

# CI

`go test -race ./...`, vet, gofmt, tidy, govulncheck; web lint, tests,
text catalog, build; the `.okf` validator; the shell scripts' tests. See
[Git and pull requests](/conventions/git-and-prs.md).

[^architecture]: docs/Architecture.md, Testing
[^agents]: AGENTS.md, Commands and Git
