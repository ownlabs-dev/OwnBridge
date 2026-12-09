---
type: Core Concept
title: Spaces
description: A set of a user's accounts with its own MCP address and rights per account; three kinds (all, custom, account) with server-wide unique slugs.
tags: [spaces, mcp, data-model]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Vocabulary, MCP endpoints and spaces
  - id: usage
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Usage.md
    title: docs/Usage.md, Spaces
---

# What a space is

A **space** (Bereich) is a set of accounts of one user with its own MCP
address and the rights per account (`space_accounts` rows, see
[Rights](/concepts/rights.md)). Programs connect to a space and never see
accounts outside it.[^architecture]

# Kinds

| Kind | Address | Notes |
|------|---------|-------|
| `all` | `/mcp/{slug}` | "All accounts", one per user, created with the user. The first user's slug is `all`, later users get `all-<local part of their email>` (a number appended when taken); changeable. New accounts are offered to it, pre-selected and read only. Cannot be deleted. |
| `custom` | `/mcp/{slug}` | chosen by the user; slug from the name. |
| `account` | `/mcp/a/{slug}` | exactly one account (`AccountID`, unique); created and deleted with it, accounts fixed, shown on the account's page and not in the list of spaces. |

Slugs are unique on the whole server, because the address carries no user.
`DefaultAccountID` is the account tools use when `mailbox` is omitted
(`own: true` in `list_mailboxes`).[^architecture] [^usage]

# Why spaces have their own addresses

OAuth tokens are bound to one address (RFC 8707), so the address is the
natural unit of a program's reach; see
[Spaces with own addresses](/decisions/spaces-with-own-addresses.md).

[^architecture]: docs/Architecture.md, Vocabulary, MCP endpoints and spaces
[^usage]: docs/Usage.md, Spaces
