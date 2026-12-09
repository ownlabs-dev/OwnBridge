---
type: Decision
title: Own JMAP client on encoding/json
description: internal/remote/jmap is a small JMAP client written on the standard library instead of a JMAP library, so OwnBridge's checks sit between every request and its answer.
tags: [decision, jmap, dependencies, security]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T23:50:00Z }
sources:
  - id: jmap-package
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/internal/remote/jmap/jmap.go
    title: internal/remote/jmap, package comment
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, New dependencies
---

# Decision

The JMAP driver ([JMAP mail driver](/subsystems/jmap-driver.md)) talks to
servers through `internal/remote/jmap`, a client written on
`encoding/json` and the guarded HTTP transport of `netguard`, not on a
third-party JMAP library.[^jmap-package]

# Why

* JMAP is plain JSON over HTTPS; the parts OwnBridge needs (session,
  method calls with back-references, /get, /set, /query, import, upload
  and download, submission, vacation response, quota) are a few hundred
  lines.
* The checks that matter sit between every request and its answer: the
  session's URLs must be on the session's origin before credentials go
  there, every answer and download is capped, server text is cleaned
  before it reaches errors, calls are split by the server's limits.
  Wrapping a library would mean checking around it instead.
* New dependencies need a good reason ([AGENTS.md](https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md)).[^agents]

# Consequences

New JMAP features (push, other data types) are added to the client by
hand. Interoperability is covered by end-to-end tests against Stalwart and
OwnMail rather than by a library's users.

[^jmap-package]: internal/remote/jmap, package comment
[^agents]: AGENTS.md, New dependencies
