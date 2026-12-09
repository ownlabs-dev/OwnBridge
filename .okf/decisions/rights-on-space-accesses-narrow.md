---
type: Decision
title: Rights on the space, accesses only narrow
description: Rights live on the space's account rows; an access (key or OAuth) can only switch to read only or no sending, so a program's reach is read in one place.
tags: [decision, rights, accesses, security]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Rights, Data model
---

# Decision

The rights per account (drafts, organise, send with policy, allowlist and
confirm, calendar, contacts) are stored on `space_accounts`. An access
carries only two narrowing switches, `ReadOnly` and `NoSend`. Effective
rights are `space rights ∩ access narrowing`.[^architecture]

# Why

* **One place to read.** To know what any program in a space may do, look
  at the space. An access never surprises with more.
* **Consent stays simple.** The OAuth consent page shows the space and
  offers two switches a person understands, instead of a matrix per
  account.
* **Fails closed.** A bug in narrowing can only take rights away compared
  to the space, never add them.

# Consequences

Different reach for two programs means two spaces, not two differently
configured accesses. Changing a space's rights changes them for every
access at once, which is intended.

[^architecture]: docs/Architecture.md, Rights, Data model
