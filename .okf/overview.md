---
type: Project Overview
title: OwnBridge at a glance
description: What OwnBridge is, how it runs, how it relates to OwnMail, and where to start reading this bundle.
resource: https://github.com/ownlabs-dev/ownbridge
tags: [overview, architecture]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
stale_after: 2027-03-01
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md (the binding design)
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md (layout, rules, workflow)
  - id: readme
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/README.md
    title: README.md
---

# Overview

OwnBridge is a self-hosted program in Go, built as the module
`github.com/ownlabs-dev/ownbridge` and licensed AGPL-3.0. It lets AI
programs work with **existing** mail, calendar and contact accounts
through the Model Context Protocol: a person adds connections to mail
servers they already use, groups them into spaces, and gives programs an
access to one space.[^architecture] [^readme]

- Mail over IMAP (reading, organising, drafts) and SMTP submission.
- Calendars over CalDAV and contacts over CardDAV, optional per account.
- Only standard protocols with a password or app password in this
  version; no Gmail/Microsoft OAuth and no files.

The mail tools keep the names, inputs and outputs of OwnMail's mailbox MCP,
so agents and prompts keep working when someone moves to OwnMail. Code
taken over from OwnMail is copied with a provenance comment, not shared
through a module ([Copy from OwnMail](/decisions/copy-from-ownmail-not-shared-module.md)).[^agents]

# One process

`ownbridge serve` is one binary and one process with one HTTP listener
(`-listen`, default `:8080`, plain HTTP behind a reverse proxy):[^architecture]

| Path | What |
|------|------|
| `/` | the web interface (React, embedded with build tag `webui`) |
| `/api/…` | the web interface's JSON API |
| `/api/auth/…` | sign-in (sesam) |
| `/mcp`, `/mcp/{slug}`, `/mcp/a/{slug}` | MCP endpoints (Streamable HTTP, stateless, JSON answers) |
| `/oauth/…`, `/.well-known/…` | OAuth 2.1 for MCP programs |

Data lives in `<data>/ownbridge.db` (SQLite: ablage and sesam tables) and
`<data>/secret.key` (the panzerschrank key that seals every account
password and waiting message).

# Running

The root `docker-compose.yml` runs OwnBridge with a small Caddy in front
for HTTPS; `deploy/ownbridge.service` runs the binary under systemd. Both
are described in `docs/Docker.md`, flags and paths in `docs/Reference.md`.

# Where to read next

* [Components](/architecture/components.md) and [Request flow](/architecture/request-flow.md).
* [Accounts](/concepts/accounts.md), [Spaces](/concepts/spaces.md), [Accesses](/concepts/accesses.md) and [Rights](/concepts/rights.md): the vocabulary everything else uses.
* [Sealed secrets](/concepts/secrets.md) and [Untrusted content](/concepts/untrusted-content.md): the rules that are easiest to break.
* [Conventions](/conventions/index.md) and [Decisions](/decisions/index.md).

[^architecture]: docs/Architecture.md (the binding design)
[^agents]: AGENTS.md (layout, rules, workflow)
[^readme]: README.md
