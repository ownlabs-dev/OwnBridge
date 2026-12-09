---
type: Convention
title: Security patterns
description: Recurring rules for permissions, secrets, remote connections, untrusted input and answers that leak nothing.
tags: [security, conventions]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Rules that are easy to break
  - id: docs-security
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Security.md
    title: docs/Security.md
---

# Permissions

* Decide only in `internal/control`; translate elsewhere
  ([Control plane](/subsystems/control-plane.md)).
* Another user's object, or an account outside the space, answers "not
  found", never "forbidden": its existence is not revealed.
* Check per call and per account, not once per connection.[^agents]

# Secrets

* Seal with a purpose that binds the row id; never change a released
  purpose ([Secrets](/concepts/secrets.md)).
* Never log, record, return or put into errors a password, key, token or
  session. Tests prove it with a known password.
* Hash what is only compared (access keys: SHA-256).

# Remote connections

* Through `netguard` only; resolve once and dial the checked address.
* TLS always; pin after confirmation, never skip verification
  ([decision](/decisions/certificate-pinning-not-skip-verify.md)).
* Byte budgets and timeouts on every connection; caps on everything read.
* Clean remote error texts with `remote.Clean`; tools answer fixed
  sentences.[^docs-security]

# Untrusted input

* Everything from remote servers and the network
  ([Untrusted content](/concepts/untrusted-content.md)); fence text
  written by others; strict, capped parsers; fuzz tests; no shell.

# Web

* Session cookie plus `X-Ownbridge-Request: 1` on changes.
* Forwarded headers only from `-trusted-proxies`.

[^agents]: AGENTS.md, Rules that are easy to break
[^docs-security]: docs/Security.md
