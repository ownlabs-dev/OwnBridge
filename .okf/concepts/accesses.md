---
type: Core Concept
title: Accesses
description: A key to one space - an access key (obr_, stored as SHA-256) or an OAuth connection; it can only narrow the space's rights.
tags: [accesses, tokens, oauth, data-model]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Vocabulary, Data model and Web API
  - id: usage
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Usage.md
    title: docs/Usage.md, Accesses
---

# What an access is

An **access** (Zugang, `accessRow`) is a key to exactly one space:[^architecture]

* kind `token`: an access key `obr_…`, shown once at creation
  (`POST /api/spaces/{id}/accesses` answers `{access, token}`, the only
  place the token appears) and stored as SHA-256 in `TokenHash` (unique).
  Optional `ExpiresAt`.
* kind `oauth`: a program connected by signing in; `OAuthClientID` and
  `OAuthGrantID` link it to sesam's OAuth server.

`LastUsedAt` is shown on the space's page. Deleting the row cuts the
program off at once.

# Narrowing only

`ReadOnly` and `NoSend` narrow what the space allows; an access has no way
to express a right the space lacks. The effective rights are
`space rights ∩ access narrowing` ([Rights](/concepts/rights.md)), and the
consent page offers the same two switches for OAuth programs. See
[Rights on space, accesses narrow](/decisions/rights-on-space-accesses-narrow.md).[^usage]

# Where an access works

An access key works at its space's address and at `/mcp`; an OAuth token
only at the address it was issued for. A credential for another space is
refused, even for the same user.

[^architecture]: docs/Architecture.md, Vocabulary, Data model and Web API
[^usage]: docs/Usage.md, Accesses
