---
type: Decision
title: Dynamic OAuth resources in sesam
description: Every space is its own OAuth protected resource, so sesam's oauthserver had to accept resources computed per request instead of one fixed audience.
tags: [decision, oauth, sesam, spaces]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, MCP endpoints and spaces
  - id: sesam
    resource: https://github.com/ownlabs-dev/sesam
    title: sesam (oauthserver plugin)
  - id: rfc9728
    resource: https://www.rfc-editor.org/rfc/rfc9728
    title: "RFC 9728: OAuth 2.0 Protected Resource Metadata"
---

# Decision

OwnBridge uses sesam's `oauthserver` plugin for MCP programs, with the
resource computed per request: the space's address
(`-public-url` + `/mcp/{slug}` or `/mcp/a/{slug}`), checked to name an
existing space of the signing-in user, published as protected-resource
metadata with path insertion (RFC 9728), and bound into the token
(RFC 8707).[^architecture] [^rfc9728]

# Why

* OwnMail and other ownlabs programs already sign in with sesam; one OAuth
  implementation to keep secure is better than two.[^sesam]
* A fixed audience per server would let a token for one space work in
  every space ([Spaces with own addresses](/decisions/spaces-with-own-addresses.md)).

# Consequences

The set of resources changes as people add and rename spaces; a token is
checked against the current address of its access's space. Renaming a
space invalidates its OAuth connections.

[^architecture]: docs/Architecture.md, MCP endpoints and spaces
[^sesam]: sesam (oauthserver plugin)
[^rfc9728]: "RFC 9728: OAuth 2.0 Protected Resource Metadata"
