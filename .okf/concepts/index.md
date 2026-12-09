# Core concepts

* [Accounts](accounts.md) - One connection to an existing mail account: IMAP and SMTP, optionally CalDAV and CardDAV, with sealed passwords, sender addresses and per-server certificate pins.
* [Spaces](spaces.md) - A set of a user's accounts with its own MCP address and rights per account; three kinds (all, custom, account) with server-wide unique slugs.
* [Accesses](accesses.md) - A key to one space: an access key (obr_, stored as SHA-256) or an OAuth connection; it can only narrow the space's rights.
* [Rights](rights.md) - read, drafts, organise, send with a policy and confirm, calendar and contacts levels; a program's rights are space rights intersected with the access's narrowing, checked per call and account.
* [Sealed secrets and frozen purposes](secrets.md) - Envelope encryption: each user has a data key sealed with the master key; account passwords and waiting messages are sealed with the user's key under purpose strings that bind the row id and never change.
* [Message and object ids](message-ids.md) - Opaque ids that encode account, folder, UIDVALIDITY and UID (or calendar path and object name), so stale ids answer not found instead of naming another message.
* [Untrusted content](untrusted-content.md) - Everything from remote servers and the network is untrusted; text written by others is fenced as data in tool output, and reading has hard limits.
