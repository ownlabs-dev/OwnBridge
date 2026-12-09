---
type: Core Concept
title: Rights
description: read, drafts, organise, send with a policy and confirm, calendar and contacts levels; a program's rights are space rights intersected with the access's narrowing, checked per call and account.
tags: [rights, permissions, sending, security]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T19:50:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Rights
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Rules that are easy to break
  - id: docs-mcp
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/MCP.md
    title: docs/MCP.md, Rights
---

# Per account in a space

Stored in `space_accounts` (`spaceAccountRow`):[^architecture]

| Right | Tools |
|-------|-------|
| `read` (always) | list_mailboxes, list_folders, search_messages, get_message, get_attachment, get_thread |
| `Drafts` | save_draft, delete_draft |
| `Organise` | set_flags, move_messages, copy_messages, delete_messages, create_folder, rename_folder, delete_folder |
| `Send` | send_message, reply_message, forward_message |
| `Calendar` `none`/`read`/`write` | calendar tools |
| `Contacts` `none`/`read`/`write` | contact tools |

# Sending

* `SendPolicy` `allowlist` (only to `allowed_recipients` patterns:
  `ann@x.de` or `@x.de`, lowercased; OwnMail's "send-inside") or `anyone`
  (OwnMail's "send-outside").
* `Confirm`: every message goes into a sealed queue in the web interface
  where a person sends or discards it; it expires after 24 hours.
* Recipients not on the allowlist count against 100 per account in a
  rolling 24 hours (`send_marks`), as in OwnMail. They are reserved before
  sending and given back when the message did not go out.
* A queued message counts when it is queued (`Marks` on the pending row,
  made at its `CreatedAt`). Discarding it, or its removal with its access
  or when its account leaves the space, gives the marks back; when it
  expires they leave the rolling window with it (`PendingTTL` equals
  `SendWindow`), so expiry needs no giving back.
* What the person sees in the queue is read from the prepared message
  (sender, every envelope recipient as To/Cc/Bcc, text up to 20 KB,
  HTML or not, attachments), never from what the program said it wrote.
* Sending from the queue re-resolves the rights as they are then
  (`SendPending`): the access that queued it, the space and the account's
  place in it must still exist (else the row is removed), and `Send`, the
  sender address and every recipient are checked again; recipients newly
  outside the allowlist are counted. A refused message keeps waiting.
  Deleting an access or taking an account out of a space removes the
  pending rows there (`store.DeleteAccess`, `store.UpdateSpace`).

# Effective rights

A program's rights are `space rights ∩ access narrowing` (`ReadOnly`,
`NoSend`). It sees only tools it may use in at least one account of the
space, and every call checks the account it touches. In `list_mailboxes`
rights are named like OwnMail's access scopes: `read`, `write` (drafts or
organise), `send-inside`/`send-outside`; OwnMail's sharing rights
(`manage`, `send-as`, `send-on-behalf`) do not occur. An access marked
read only keeps reading mail and reading calendars and contacts; no
sending removes `send` (and with it `confirm`).[^docs-mcp]

Rights are decided only in `internal/control` (`control.Access` and its
methods); `internal/mcpd` and `internal/api` only translate.[^agents] See
[Control plane](/subsystems/control-plane.md).

[^architecture]: docs/Architecture.md, Rights
[^agents]: AGENTS.md, Rules that are easy to break
[^docs-mcp]: docs/MCP.md, Rights
