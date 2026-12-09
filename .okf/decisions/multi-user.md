---
type: Decision
title: Several users on one server
description: One installation serves several people with strictly separated data; the first user is admin, admins invite others and can set per-user limits.
tags: [decision, users, multi-user]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Vocabulary, Data model, Web API
---

# Decision

OwnBridge has users from the start. The first one becomes admin with the
setup code; admins add users and may make them admins. Every user sees only
their own accounts, spaces, accesses, waiting messages and activity;
nothing is shared, and admins do not see other users' accounts. Admins can
limit how many accounts, spaces and accesses a user may have
(`max_accounts`, `max_spaces`, `max_accesses`, set with
`PATCH /api/users/{id}`).[^architecture]

# Why

* A household or a small team runs one server instead of one each.
* Adding users later would touch every table and every permission check;
  starting with a `UserID` on every row and "not found" for others' rows
  is cheap now.

# Consequences

Space slugs are unique per server, so later users' "All accounts" are
`all-<name>`. Every operation in control filters by the acting user.

[^architecture]: docs/Architecture.md, Vocabulary, Data model, Web API
