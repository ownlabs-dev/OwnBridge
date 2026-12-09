---
type: Decision
title: Copy code from OwnMail, no shared module
description: Code taken from OwnMail is copied with a provenance comment instead of being moved into a shared module, keeping both projects free to change.
tags: [decision, ownmail, code-reuse]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Packages
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Layout
---

# Decision

Code OwnBridge takes from OwnMail (message reading, composing replies and
forwards, the connection byte budget, the MCP tool shapes) is copied into
OwnBridge's own packages and marked
`// From ownmail <path> (<commit>), adapted: …`. There is no shared
module between the two.[^architecture] [^agents]

# Why

* OwnMail reads mail from its own storage, OwnBridge over IMAP; the copied
  code changes on the way, and a shared module would have to serve both
  with options.
* A shared module couples releases: a fix for one project waits for, or
  breaks, the other.
* The comment keeps the link: a fix in OwnMail can be looked for and
  carried over on purpose.

# Consequences

The MCP compatibility is a promise kept by tests and review, not by
shared code: the mail tools' names and fields are compared with OwnMail's
`internal/mail/mcpd`.

[^architecture]: docs/Architecture.md, Packages
[^agents]: AGENTS.md, Layout
