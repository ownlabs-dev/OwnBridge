---
type: Core Concept
title: Message and object ids
description: Opaque ids that encode account, folder, UIDVALIDITY and UID (JMAP - the Email id; or calendar path and object name), so stale ids answer not found instead of naming another message.
tags: [mcp, ids, imap, jmap, dav]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T23:50:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, MCP endpoints and spaces, Calendar tools
---

# Shape

* Messages over IMAP: `<account address>/<base64url folder name>/<uidvalidity>/<uid>`.
* Messages over JMAP: `<account address>/j/<Email id>` (the marker `j`
  keeps them apart from IMAP ids; the Email id is 1 to 255 characters of
  URL-safe base64, RFC 8620). JMAP keeps an Email's id when it moves or
  its mailbox is renamed, so these ids stay valid where IMAP ids go stale
  ([JMAP mail driver](/subsystems/jmap-driver.md)).
* Events: `<account>/<b64url calendar path>/<b64url object name>[#<recurrence-id>]`.
* Contacts follow the same pattern with the address book path.

Programs treat them as opaque and pass them back unchanged.[^architecture]

# Why this shape

OwnBridge keeps no copy of mail ([No local search index](/decisions/no-local-search-index-v1.md)),
so an id must point at the remote object by itself. IMAP UIDs are only
stable together with the folder's UIDVALIDITY: after a rename of the
folder or a new UIDVALIDITY the same UID can name another message.
Carrying both means a stale id answers "not found" instead of acting on
the wrong message.

The account address in the id is checked against the space like a
`mailbox` input: an id of an account outside the space is "not found".
Moving or copying between two accounts is not supported in this version.

# Rules

* Parsing ids is untrusted input: strict, length-capped, fuzz-tested.
* Each mail driver owns the format after `<account address>/`
  (`mailid` for IMAP, `jmapdriver.ParseID` for JMAP).
* Changing the format breaks every id a program holds; treat it like a
  stored format.

[^architecture]: docs/Architecture.md, MCP endpoints and spaces, Calendar tools
