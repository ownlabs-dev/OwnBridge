---
type: Decision
title: Private addresses only with a flag
description: Connections to non-public addresses are refused unless the operator starts OwnBridge with -allow-private-hosts; names are resolved once and the checked address is dialled.
tags: [decision, netguard, ssrf, security]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Remote connections
  - id: docs-reference
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Reference.md
    title: docs/Reference.md, Flags
---

# Decision

`internal/netguard` refuses loopback, private, link-local, CGNAT,
multicast and other non-public addresses unless OwnBridge runs with
`-allow-private-hosts` (`OWNBRIDGE_ALLOW_PRIVATE_HOSTS`). It resolves a
name once and dials exactly the address it checked. The same applies to
IMAP, SMTP, DAV (including redirects) and autodetect.[^architecture] [^docs-reference]

# Why

* Users type in host names. Without the check, any user could make
  OwnBridge connect to services in the server's own network (cloud
  metadata, databases, admin panels): server-side request forgery.
* Resolving once and dialling the checked address closes DNS rebinding
  between check and connect.
* A flag set by the operator, not a per-user setting: whoever runs the
  server decides whether its network is reachable, for everyone on it.

# Consequences

A mail server at home or in the same network needs the flag (and usually
a pinned certificate). The flag lifts the refusal for all users of the
installation; docs say to use it only when needed.

[^architecture]: docs/Architecture.md, Remote connections
[^docs-reference]: docs/Reference.md, Flags
