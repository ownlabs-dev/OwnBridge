---
type: Subsystem
title: Store on ablage
description: internal/store keeps ownbridge.db as typed ablage repositories with string ids, no joins and additive-only schema changes.
tags: [store, sqlite, ablage, data-model]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Data model
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Schema changes
  - id: ablage
    resource: https://github.com/ownlabs-dev/ablage
    title: ablage
---

# Shape

`<data>/ownbridge.db` is SQLite (modernc, no cgo) holding ablage
repositories and sesam's `auth_*` tables. The rows are declared as structs
in `internal/store/repos.go`: users, accounts, identities, spaces,
space_accounts, allowed_recipients, accesses, pending_sends, send_marks,
activity, settings. Times are whole seconds; optional fields are
pointers.[^architecture] [^ablage]

# Rules

* **Schema changes are row-struct changes.** ablage only adds tables,
  fields and indexes; never rename or repurpose a field or a stored value.[^agents]
* **No joins.** Load related rows in batches (e.g. all `space_accounts` of
  a list of spaces, then their accounts by id).
* References carry their delete behaviour in the struct tags (`cascade`,
  `setnull`): deleting a user removes everything of theirs; deleting an
  account removes its identities, its account space, its space rows and
  waiting messages.
* Uniqueness that matters for security is enforced by the database:
  `users.Email`, `spaces.Slug` (server-wide), `accesses.TokenHash`.

[^architecture]: docs/Architecture.md, Data model
[^agents]: AGENTS.md, Schema changes
[^ablage]: ablage
