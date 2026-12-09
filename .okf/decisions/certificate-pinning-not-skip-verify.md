---
type: Decision
title: Certificate pinning, never skip verification
description: Self-signed certificates are accepted only by pinning the SHA-256 fingerprint the person confirmed; there is no switch to turn verification off.
tags: [decision, tls, security, remote]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Remote connections
  - id: docs-security
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Security.md
    title: docs/Security.md, Certificates
---

# Decision

TLS is required for every remote connection (implicit TLS or STARTTLS).
Certificates are verified normally. For a certificate that does not verify
(typically self-signed on someone's own server) the connection test shows
its SHA-256 fingerprint, subject and expiry; when the person confirms it,
the fingerprint of the leaf certificate's DER is stored in the account's
`IMAPPin`, `SMTPPin` or `DAVPin` and from then on exactly that
certificate is accepted for that server. There is never a "skip
verification".[^architecture]

# Why

* An "insecure" switch is turned on once and forgotten; afterwards anyone
  in between can read the password at every sign-in.
* A pin is as convenient for the person (one confirmation) and keeps
  protection: a different certificate fails.
* Own servers with self-signed certificates are a main use case
  (Dovecot at home, a local OwnMail), so refusing them outright is no
  option.[^docs-security]

# Consequences

When such a server renews its certificate, the connection fails until the
new fingerprint is confirmed; the error says so. Pins are per account and
server, never global.

[^architecture]: docs/Architecture.md, Remote connections
[^docs-security]: docs/Security.md, Certificates
