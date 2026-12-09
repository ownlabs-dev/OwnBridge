---
type: Architecture
title: Request flow
description: How an MCP call, a web API request and an OAuth sign-in move through the packages to a remote server and back.
tags: [architecture, mcp, api, flow]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md
  - id: docs-mcp
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/MCP.md
    title: docs/MCP.md
---

# An MCP tool call

1. A program posts JSON-RPC to `/mcp/{slug}` (or `/mcp/a/{slug}`, or `/mcp`
   with an access key). `internal/mcpd` checks the body size (32 MB),
   refuses batches, and authenticates: an access key (`obr_…`, looked up
   by SHA-256) or an OAuth token whose `resource` is exactly this address.[^architecture]
2. mcpd asks `internal/control` for the `control.Access` of that access in
   that space: the space's accounts with `space rights ∩ access narrowing`.
   Only tools allowed for at least one account are listed.
3. On a call, mcpd applies the rate limits (per access, per account, 4
   concurrent calls per account) and translates the input. The operation
   in `control` checks the right for the account the call touches
   (resolved from `mailbox` or the message id) and calls `internal/mail`,
   `internal/calendar` or `internal/contacts`.
4. These use the remote layer: an IMAP connection from the account's pool,
   an SMTP submission or a DAV request, each dialled through `netguard`
   with the account's pin and a byte budget; the password is opened from
   the sealed value only for signing in.
5. The answer goes back through mcpd, which fences text written by others
   as data and turns errors into fixed sentences.[^docs-mcp]

Sending adds the policy check (allowlist, the 100-recipient cap, rows in
`send_marks`) and, with **confirm**, stores a sealed `pending_sends` row
instead of submitting; the answer then has `pending: true`.

# A web API request

The browser sends the session cookie (sesam) and, on changes,
`X-Ownbridge-Request: 1`. `internal/api` decodes (1 MB body), builds the
`Actor` from the session and calls `control`; errors become
`{"error", "code", "params"}`.[^architecture]

# An OAuth sign-in

The program reads `/.well-known/oauth-protected-resource/mcp/{slug}`,
registers or identifies itself, and sends the person to `/oauth/…`
(sesam `oauthserver`). After sign-in, the web interface shows the consent
(`GET /api/oauth/requests/{id}`); the person's choice, with narrowing,
creates an `accesses` row of kind `oauth` and the program gets a token
bound to the space's address. See [OAuth](/subsystems/oauth.md).

[^architecture]: docs/Architecture.md
[^docs-mcp]: docs/MCP.md
