---
type: Subsystem
title: MCP endpoints
description: internal/mcpd serves one MCP endpoint per space plus /mcp, authenticates, applies limits, offers only allowed tools and fences content.
tags: [mcp, tools, limits, ownmail-compatibility]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T23:30:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, MCP endpoints and spaces, Limits
  - id: docs-mcp
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/MCP.md
    title: docs/MCP.md
  - id: ownmail-tools
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/mcpd/tools.go
    title: OwnMail internal/mail/mcpd/tools.go and send.go (the mailbox MCP)
---

# Endpoints

Streamable HTTP with the official go-sdk, stateless, JSON answers, no
batches: `/mcp/{slug}` and `/mcp/a/{slug}` per space, `/mcp` for access
keys in their own space. A missing or wrong credential gets `401` with the
space's protected-resource metadata. Server instructions name the space
and its accounts.[^architecture]

# Tools

* **Mail tools** keep OwnMail's mailbox MCP names, JSON field names and
  meanings; additions are optional fields only.[^ownmail-tools] The
  differences, listed in `docs/MCP.md` ("Compatibility with OwnMail"):
  * `get_out_of_office`/`set_out_of_office` only for accounts whose
    server has an out-of-office reply (ManageSieve with vacation, or
    JMAP), as the connection test found it; turning it on needs send to
    anyone without confirm, off needs organise
    (`control.Access.MayOutOfOffice`);
  * `sentOut` gains `pending` and `confirm_hint` (empty `message_id`)
    when the message waits for a person;
  * the results of `set_flags`, `move_messages`, `copy_messages`,
    `delete_messages` gain `warning`;
  * `list_mailboxes`: rights `read`, `write`, `send-inside`,
    `send-outside`; `own` is the space's default account; `shared` false
    and `send_on_behalf` empty; `send_as` the account's identities;
    added `quota`, and after an account the shared and other people's
    mailboxes its server lists (their folders are among the account's
    folders under the server's names, e.g. `shared/bob@example.com/x`);
  * moving and copying only within an account.
* **Calendar and contact tools** are defined in `docs/Architecture.md`:
  all-day events take and return `end` as the last day, included; a day
  as `end` of `search_events` includes that day; contacts carry
  `emails[{email,type}]`, `phones[{number,type}]` and
  `addresses[{street,city,region,postal_code,country,type}]`;
  `search_events` and `search_contacts` answer `stopped` when there were
  more than `limit`. `list_calendars`, `list_address_books` and the
  searches without `mailbox` (and without an id) work on every account of
  the space that has calendars or contacts and allows reading them.
* Only tools allowed in at least one account of the space are listed;
  every call is checked again in control for its account.[^docs-mcp]

# Limits

Every request counts against its access; a tool call also against the
account it touches (by `mailbox` or id, else the default account).
1000 ids per call; 50 results per page; a search reads at most 256 MB and
runs at most 10 s, then answers `next_cursor`; 200 KB text; 10 MB
attachment; 32 MB request body, read only after the token was checked
(from the headers); 64 requests in flight, 8 per client address (counted
before authentication; the address comes from the API's `ClientIP`, which
knows the trusted proxies); 600 requests per access and 1200 per account
in 5 minutes; 4 concurrent tool calls per account (`429` with
`Retry-After`).

# Output

Answers with text written by others (folder names and the out-of-office
reply's subject and text included) are fenced as data
([Untrusted content](/concepts/untrusted-content.md)); errors are fixed
sentences.

[^architecture]: docs/Architecture.md, MCP endpoints and spaces, Limits
[^docs-mcp]: docs/MCP.md
[^ownmail-tools]: OwnMail internal/mail/mcpd/tools.go and send.go (the mailbox MCP)
