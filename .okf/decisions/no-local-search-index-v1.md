---
type: Decision
title: No local search index in version 1
description: OwnBridge keeps no copy of mail; searches run on the mail server with time and byte budgets and continue with a cursor.
tags: [decision, search, imap, privacy]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Limits, Message ids
---

# Decision

OwnBridge stores no mail, no headers and no index. `search_messages`
asks the IMAP server (SEARCH), reads at most 256 MB and runs at most 10 s
per call, then answers with `next_cursor` (or `stopped`) so the program
continues.[^architecture]

# Why

* **Less to protect.** A copy of every connected mailbox would make
  OwnBridge's database as sensitive as the mail servers themselves, and
  its backups too.
* **Always current.** No sync to fall behind, no deleted mail that lives on
  in an index.
* **Small server.** Many accounts per installation without disk growing
  with their mail.

# Consequences

Search quality is the server's: some providers search bodies poorly or
slowly. Ids must point at the remote object by themselves
([Message ids](/concepts/message-ids.md)). An index may come later as an
opt-in per account; that would be a new decision.

[^architecture]: docs/Architecture.md, Limits, Message ids
