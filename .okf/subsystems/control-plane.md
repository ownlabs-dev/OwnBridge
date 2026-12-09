---
type: Subsystem
title: Control plane
description: internal/control - every operation and permission check, the Actor and control.Access, users, the activity log.
tags: [control, permissions, users, activity]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T22:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Packages, Rights, Web API
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Rules that are easy to break
---

# Role

`internal/control` is the single place where operations live and where
permissions are decided. `internal/api` and `internal/mcpd` decode input,
call control, and encode the answer; they never decide what is
allowed.[^agents]

# Actors

* A **user** acting through the web interface (session). Users see only
  their own accounts, spaces, accesses, waiting messages and activity;
  anything else answers "not found". Admins additionally manage users.
* A **program** acting through an access: `control.Access` holds the
  space, its accounts and `space rights ∩ access narrowing`; its methods
  check the right for the account each call touches.[^architecture]

# Users

The first user is created with the setup code from the log and becomes
admin; their "All accounts" space gets the slug `all`. Admins add users
(`POST /api/users`); every new user gets an `all` space of their own.
Nothing is shared between users.

# Internal reads and hooks

Some callers act for an access that was already checked, or before anyone
signed in, and still go through control instead of the store:

* `AccountCreds`, `AccountDAVCreds`: an account's opened passwords, for
  `internal/bridge` when it connects.
* `AccountSettings`: address, name, sent copy mode, folder overrides and
  DAV addresses of an account (no secrets), read on every tool call.
* `SpaceKindBySlug`: whether a slug names a space and its kind, for
  `internal/oauth`'s check of a resource address.
* `OnAccountChanged(func(accountID))`: called after an account was
  updated or deleted (also with its user); `internal/bridge` registers
  `Accounts.Forget` to drop pooled connections and cached DAV homes. It
  replaced comparing a fingerprint of the settings on every call: every
  change goes through control, and calls running at that moment cannot
  keep old settings alive (the pool closes connections of an older
  generation when they come back).

These take no `Actor` and check no rights: call them only after
`control.Access` allowed the operation, or for data that reveals nothing
(the kind of a slug).

# Activity

Every change and every send becomes an `activityRow` (`Seq`, `At`,
`UserID`, `Actor`, `Action`, `Target`, `Detail`): who (a person, or a
program through an access), what, which account or space. Never secrets,
never mail content.

# Errors

Errors carry a stable code; the API maps them to
`{"error": "<English text>", "code": "<stable code>", "params": {…}}` and
the web interface words them.

[^architecture]: docs/Architecture.md, Packages, Rights, Web API
[^agents]: AGENTS.md, Rules that are easy to break
