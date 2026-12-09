---
type: Subsystem
title: OAuth for MCP programs
description: internal/oauth with sesam's oauthserver - discovery per space address, dynamic registration, PKCE, consent with narrowing, tokens bound to one space.
tags: [oauth, mcp, sesam, security]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T22:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, MCP endpoints and spaces, Web API
  - id: docs-mcp
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/MCP.md
    title: docs/MCP.md, Signing in
  - id: sesam
    resource: https://github.com/ownlabs-dev/sesam
    title: sesam (sign-in and oauthserver plugin)
---

# Flow

1. A space's address answers `401` naming
   `/.well-known/oauth-protected-resource/mcp/{slug}` (RFC 9728 path
   insertion), which names the authorization server.
2. The program registers (dynamic client registration) or identifies
   itself by its metadata document; authorization code with PKCE (S256).
3. The person signs in (sesam) and the web interface shows the consent:
   `GET /api/oauth/requests/{id}` → client name and address, the space with
   its accounts, the redirect host; `POST` with `{approve, read_only,
   no_send}`.
4. Approving creates an `accesses` row of kind `oauth`; the token's
   `resource` (RFC 8707) is the space's address under `-public-url`.[^architecture] [^docs-mcp]

# Needs `-public-url`

Without `-public-url` the OAuth server is not set up: `/oauth/…` and
`/.well-known/…` answer `404` and programs connect only with access keys.
The issuer, the endpoints (`/oauth/authorize`, `/oauth/token`,
`/oauth/revoke`, `/oauth/register`, `/oauth/consent`) and every resource
are built from it. Dynamic registration is limited to 20 per client
address and hour; programs never approved are removed after 24 hours.
Whether a resource names an existing space of the right kind is asked
through `control.Service.SpaceKindBySlug` (cached for 15 seconds).

# Rules

* A token is accepted only at the address it was issued for; `/mcp` is not
  offered in discovery and refuses OAuth tokens of a space.
* Consent can only narrow ([Accesses](/concepts/accesses.md)).
* Removing the access revokes the grant.
* Resources are dynamic (one per space), which sesam's OAuth server had to
  support: see [Dynamic OAuth resources in sesam](/decisions/sesam-dynamic-oauth-resources.md).[^sesam]

[^architecture]: docs/Architecture.md, MCP endpoints and spaces, Web API
[^docs-mcp]: docs/MCP.md, Signing in
[^sesam]: sesam (sign-in and oauthserver plugin)
