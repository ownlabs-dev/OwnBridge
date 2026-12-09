---
type: Architecture
title: Component map
description: One entry per package and top-level folder, with what it owns and the rule it must keep.
tags: [architecture, packages]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T22:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Packages
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Layout
---

# Packages

| Package | Owns | Rule |
|---------|------|------|
| `cmd/ownbridge` | `serve`, `version`, `admin reset-password`; flags with `OWNBRIDGE_*` environment (`flags.go`) | flags and variable names are part of the interface people configure |
| `internal/control` | every operation and every permission check (`Actor`, `control.Access`) | the only place rights are decided ([Control plane](/subsystems/control-plane.md)) |
| `internal/store` | ablage repositories, row structs in `repos.go` | additive schema only, no joins ([Store](/subsystems/store-ablage.md)) |
| `internal/secrets` | the panzerschrank box and the purpose strings | purposes frozen once released ([Secrets](/concepts/secrets.md)) |
| `internal/netguard` | which addresses may be dialled; the dialer; byte-budget connections | every outgoing connection goes through it ([Remote layer](/subsystems/remote-layer.md)) |
| `internal/remote` | `Endpoint`, `Creds`, TLS pinning, `remote.Clean` | never a "skip verification" |
| `internal/remote/imap`, `smtp`, `dav` | IMAP pool and connection test, SMTP submission, CalDAV/CardDAV clients | TLS always; size limits on everything read |
| `internal/autodetect` | settings for an address: provider list, DNS SRV, `autoconfig.<domain>` | no third-party lookup ([decision](/decisions/no-third-party-autoconfig-lookup.md)) |
| `internal/msgtext`, `internal/compose` | reading messages, building drafts, replies and forwards (from OwnMail) | provenance comment on copied code |
| `internal/mail`, `internal/calendar`, `internal/contacts` | operations on accounts over the remote layer, without MCP | take already-checked access from control |
| `internal/bridge` | wiring of the remote layer and the operation packages to control: `Remote` (connection test, autodetect), `Sender` (queued messages), `Accounts` (accounts for mail, calendar, contacts; `Forget` on account changes) | reads accounts only through control, never the store; checks no rights itself |
| `internal/mcpd` | the MCP endpoints: authentication, space, limits, tools, fencing | only translates ([MCP endpoints](/subsystems/mcp-endpoints.md)) |
| `internal/oauth` | OAuth for MCP programs with sesam's `oauthserver`, consent with narrowing | tokens bound to one space's address ([OAuth](/subsystems/oauth.md)) |
| `internal/api` | the web interface's HTTP API, one file per area | only translates; errors as `{error, code, params}` |
| `internal/webui` | serving the embedded web interface (build tag `webui`) | built from `web/` ([Web UI](/subsystems/web-ui.md)) |
| `web/` | the React app (Vite, ui-sdk) | own rules in `web/AGENTS.md` |

[^architecture] [^agents]

# Other folders

* `scripts/`: the CI path filter, release version and notes, the wiki copy.
* `deploy/`: the systemd unit. `docker-compose.yml`: OwnBridge with Caddy.
* `docs/`: user documentation, copied to the wiki; `docs/Architecture.md` is the binding design.
* `.okf/`: this bundle. `.claude/skills/`: the `okf` and `okf-validate` skills.

[^architecture]: docs/Architecture.md, Packages
[^agents]: AGENTS.md, Layout
