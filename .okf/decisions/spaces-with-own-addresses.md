---
type: Decision
title: Spaces with their own addresses
description: Programs connect to a space with its own MCP address instead of one endpoint for all accounts, because OAuth tokens bind to an address and a person wants different reach for different programs.
tags: [decision, spaces, mcp, oauth]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Vocabulary, MCP endpoints and spaces
  - id: rfc8707
    resource: https://www.rfc-editor.org/rfc/rfc8707
    title: "RFC 8707: Resource Indicators for OAuth 2.0"
---

# Decision

Every space has its own MCP address (`/mcp/{slug}`, `/mcp/a/{slug}` for
an account's own space). OAuth tokens are bound to that address and refused
anywhere else; access keys belong to one space. `/mcp` exists only for
programs set up by hand with an access key.[^architecture]

# Why

* **Reach per program.** A person wants the travel assistant to see one
  account read only and the support agent to send from another. A space
  is exactly that set, and its address makes the choice visible in the
  program's settings.
* **OAuth binds to an address.** With resource indicators (RFC 8707) a
  token names the resource it is for. One address per space lets the
  standard mechanism enforce the boundary, without custom scopes that
  programs would not understand.[^rfc8707]
* **Compatibility with OwnMail.** Inside a space, the mail tools behave like
  OwnMail's mailbox MCP, where `mailbox` chooses among the mailboxes a
  person may use; a space is that list.

# Consequences

Slugs are unique on the server (the address carries no user), so later
users' "All accounts" get `all-<name>`. Changing a slug or `-public-url`
means connecting OAuth programs again.

[^architecture]: docs/Architecture.md, Vocabulary, MCP endpoints and spaces
[^rfc8707]: "RFC 8707: Resource Indicators for OAuth 2.0"
