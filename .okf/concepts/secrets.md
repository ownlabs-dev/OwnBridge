---
type: Core Concept
title: Sealed secrets and frozen purposes
description: Envelope encryption - each user has a data key sealed with the master key; account passwords and waiting messages are sealed with the user's key under purpose strings that bind the row id and never change.
tags: [secrets, security, storage-format]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T19:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Secrets
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, purpose strings and secrets rules
  - id: panzerschrank
    resource: https://github.com/ownlabs-dev/panzerschrank
    title: panzerschrank
---

# Rule

Passwords, access keys, OAuth tokens and sessions never appear in logs,
activity entries, API answers, error messages or tool output. The API says
only whether a password is set. The one exception is the one-time setup
code, printed to the log on purpose.[^agents]

# Sealing: a master key and a key per user

Secrets in `ownbridge.db` are sealed with
[panzerschrank](https://github.com/ownlabs-dev/panzerschrank)
(`internal/secrets`) in two levels (envelope encryption):

* The **master key** comes from a replaceable `KeySource`: the file
  `<data>/secret.key` by default.
* Each **user** has a random data key, stored in `userRow.SealedKey`,
  sealed with the master key.
* Account passwords and waiting messages are sealed with **that user's
  key**.

The purpose passed to `Seal`/`Open` is authenticated data: **changing it
makes every stored value unreadable**.[^panzerschrank]

| What | Sealed with | Purpose (frozen once released) |
|------|-------------|--------------------------------|
| a user's data key (`userRow.SealedKey`) | master key | `"ownbridge user key\x00" + userID` |
| account passwords (`SecretIMAP`, `SecretSMTP`, `SecretDAV`) | the user's key | `"ownbridge account secret\x00" + accountID + "\x00" + ("imap"\|"smtp"\|"dav")` |
| waiting messages (`pendingSendRow.Sealed`, `Summary`) | the user's key | `"ownbridge pending send\x00" + pendingID` |

[^architecture]

Deleting a user deletes their key: their passwords cannot be opened from
old backups once no backup holds that key any more. The master key never
seals account data directly, so replacing its source only
re-seals the user keys.

Binding the row id into the purpose means a sealed value copied to another
row does not open. A new kind of secret gets a new purpose string.

Access keys are not sealed but hashed (SHA-256): they are never needed in
clear again.

# Remote errors

Errors from remote servers go through `remote.Clean` (password and user
name removed, cut to 300 bytes, printable only). MCP tools return fixed
sentences; only the connection test in the web interface shows the cleaned
server text.[^architecture]

# Losing the key

Without the master key (`secret.key`) no user key opens: every password
must be entered again and waiting messages are lost. Backups take the
database and the key file together.

[^architecture]: docs/Architecture.md, Secrets
[^agents]: AGENTS.md, purpose strings and secrets rules
[^panzerschrank]: panzerschrank
