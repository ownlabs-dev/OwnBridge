---
type: Core Concept
title: Accounts
description: One connection to an existing mail account - IMAP and SMTP, optionally CalDAV and CardDAV, with sealed passwords, sender addresses and per-server certificate pins.
tags: [accounts, imap, smtp, dav, data-model]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T22:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Vocabulary and Data model
  - id: usage
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Usage.md
    title: docs/Usage.md, Accounts
  - id: docs-mcp
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/MCP.md
    title: docs/MCP.md, Sending
---

# What an account is

An **account** (Konto) belongs to one user and is one connection to a mail
account that already exists elsewhere: IMAP and SMTP (both required),
optionally a CalDAV and a CardDAV address. It has a primary address (the
`mailbox` value in tools) and further sender addresses (`identities`
rows) it may send as.[^architecture]

# Stored fields (`accountRow`)

* Per server: host, port, TLS mode (`"tls"` implicit or `"starttls"`),
  user, and a pin (`IMAPPin`, `SMTPPin`, `DAVPin`: SHA-256 hex of the leaf
  certificate's DER; empty means normal verification). See
  [Certificate pinning](/decisions/certificate-pinning-not-skip-verify.md).
* Sealed passwords `SecretIMAP`, `SecretSMTP`, `SecretDAV`; SMTP and DAV
  empty mean "same as IMAP". See [Secrets](/concepts/secrets.md).
* `SentCopy` (`"auto"|"on"|"off"`) and folder overrides for Sent, Drafts
  and Trash (empty means detect from special-use attributes). `auto` keeps
  a copy in Sent unless the submission server is known to keep one itself
  (`internal/mail` `savesSent`: Gmail's and Microsoft's servers); it is a
  heuristic, so people can set `on` or `off`.[^docs-mcp]
* `CheckedAt` and `CheckCode`: the last connection test's result.

# Lifecycle

Adding an account runs autodetect (provider list, DNS SRV,
`autoconfig.<domain>`), then the connection test; nothing is stored before
it works. A self-signed certificate is pinned only after the person
confirmed its fingerprint. The new account gets its own space of kind
`account` and is offered to the user's "All accounts" space (pre-selected,
read only). Deleting it cascades to its identities, its space, its rows in
other spaces and its waiting messages; nothing on the remote server
changes.[^usage]

The API never returns passwords, only whether one is set (`has`).

# Changing an account

* A stored password is only ever sent to the server it was entered for:
  changing the host or user name of IMAP or SMTP, or the host of the DAV
  addresses, makes control refuse the change with
  `password_for_new_server` until that password is entered again. A stolen
  session cannot point an account at its own server and collect the
  password. Ports and TLS modes may change freely.
* After an account is updated or deleted (also when its user is deleted),
  control calls the hooks registered with `OnAccountChanged`;
  `internal/bridge` drops the account's pooled IMAP connections and cached
  DAV homes, so the next tool call uses the new settings. Settings are
  read from control on every call (`control.Service.AccountSettings`).

[^architecture]: docs/Architecture.md, Vocabulary and Data model
[^usage]: docs/Usage.md, Accounts
[^docs-mcp]: docs/MCP.md, Sending
