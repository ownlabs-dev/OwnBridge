---
type: Subsystem
title: Remote layer
description: netguard, remote, imap, smtp, dav and autodetect - how OwnBridge reaches mail, calendar and contact servers safely.
tags: [remote, imap, smtp, caldav, carddav, netguard, tls]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T23:30:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Remote connections, Packages
  - id: docs-security
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Security.md
    title: docs/Security.md
  - id: docs-providers
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Providers.md
    title: docs/Providers.md
---

# netguard

`netguard.Policy{AllowPrivate}` resolves a name once, refuses non-public
addresses unless `-allow-private-hosts` is set, and dials exactly the
checked address. `netguard.LimitConn` (from OwnMail's `transfer.limitConn`)
gives every connection a byte budget and an idle timeout. Every outgoing
connection uses it: IMAP, SMTP, DAV (as the HTTP transport, including
redirects) and autodetect. See [Private hosts flag](/decisions/private-hosts-flag.md).[^architecture]

# remote

Shared types: `Endpoint` (host, port, TLS mode, pin), `Creds`, TLS
configuration with optional pinning, and `remote.Clean` for server error
texts. TLS is required (implicit or STARTTLS); a pin replaces chain
verification with an exact match of the leaf certificate's SHA-256, set
only after the person confirmed it. See
[Certificate pinning](/decisions/certificate-pinning-not-skip-verify.md).

# imap, smtp, dav

* `remote/imap` (go-imap v2 client): connect, capabilities, folder roles
  from special-use attributes, the connection test (counts folders), a
  pool per account (at most 2, closed after 5 minutes idle, memory only).
  `Pool.Forget` closes an account's idle connections and makes the ones in
  use close when they come back; `internal/bridge` calls it when control
  reports a changed or deleted account.
  With NAMESPACE and ACL it lists other users' and public folders with
  MYRIGHTS (`SharedMailboxes`), and reads QUOTA of the INBOX root
  (`Quota`); the IMAP mail driver adds those folders after the account's
  own when the account has the `shared` capability.
* `remote/sieve`: a ManageSieve client (RFC 5804; STARTTLS or implicit
  TLS, pinning, byte budget) and OwnBridge's out-of-office script
  (`ownbridge`, its settings on one comment line, counted as OwnBridge's
  only while it is exactly what they generate). Any other active script
  is "hand written" and never replaced. `internal/bridge` (`TestSieve`,
  `ManageSieve`) connects it to the connection test and to the IMAP
  driver; it signs in with the IMAP user and password, at the IMAP host
  and port 4190 unless the account names another server.
* `remote/smtp` (go-smtp): submission over 465 (TLS) or 587 (STARTTLS),
  never plaintext; connection test signs in without sending.
* `remote/dav` (go-webdav caldav/carddav): discovery, size limits on
  answers. See [go-webdav for DAV](/decisions/go-webdav-for-dav.md).

# autodetect

Settings for an address from a built-in provider list
(`docs/Providers.md`), DNS SRV (RFC 6186, RFC 6764) and
`autoconfig.<domain>`; the answer names its `source`. See
[No third-party autoconfig lookup](/decisions/no-third-party-autoconfig-lookup.md).[^docs-providers]

# Above the layer

`internal/mail`, `internal/calendar` and `internal/contacts` implement the
operations (search, read, flag, move, compose and submit; event and
contact CRUD with ETags), using `internal/msgtext` and `internal/compose`
copied from OwnMail.[^docs-security]

[^architecture]: docs/Architecture.md, Remote connections, Packages
[^docs-security]: docs/Security.md
[^docs-providers]: docs/Providers.md
