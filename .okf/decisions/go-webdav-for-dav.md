---
type: Decision
title: go-webdav for CalDAV and CardDAV
description: The DAV clients use emersion/go-webdav with OwnBridge's transport and limits instead of a client written from scratch.
tags: [decision, caldav, carddav, dependencies]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Packages, Testing
  - id: go-webdav
    resource: https://github.com/emersion/go-webdav
    title: emersion/go-webdav
---

# Decision

`internal/remote/dav` uses `github.com/emersion/go-webdav` (its
`caldav` and `carddav` clients) with an HTTP client whose transport
dials through `netguard` and whose answers are size-limited. Tests run
against go-webdav's server in `httptest`.[^architecture] [^go-webdav]

# Why

* The same author's go-imap, go-smtp, go-message and go-vcard are already
  dependencies; go-webdav fits them and covers discovery, PROPFIND,
  REPORT queries and multiget.
* A server implementation in the same library gives realistic tests
  without a network.
* Writing a DAV client from scratch would be a large, error-prone piece
  of XML handling for no gain.

# Consequences

OwnBridge controls the transport (netguard, TLS pin, timeouts, byte
budget) and caps what it reads; provider quirks are handled around the
library, not by forking it.

[^architecture]: docs/Architecture.md, Packages, Testing
[^go-webdav]: emersion/go-webdav
