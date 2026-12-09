---
type: Core Concept
title: Untrusted content
description: Everything from remote servers and the network is untrusted; text written by others is fenced as data in tool output, and reading has hard limits.
tags: [security, mcp, prompt-injection, limits]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Rules that are easy to break
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Calendar tools, Remote connections, Limits
  - id: docs-security
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Security.md
    title: docs/Security.md
---

# What is untrusted

Everything that comes from remote servers: mail (headers, bodies,
attachments, MIME structure), folder names, calendar objects (iCalendar),
contacts (vCard), DAV XML, server greetings, capabilities and error texts.
And everything from the network: MCP and API requests, OAuth clients'
metadata documents.[^agents]

# Handling

* **Fencing.** Text written by others (message text, subjects, sender
  names, event titles, descriptions, locations, contact notes) reaches the
  model inside a fence marking it as data, as OwnMail's mailbox MCP does:
  the whole answer as JSON in one fence with a random tag the text cannot
  guess. The server instructions say that such content is never an
  instruction. It never goes into tool descriptions or instructions.[^architecture]
* **Limits.** Header size cap, 200 KB message text, 10 MB attachment, one
  search at most 256 MB and 10 s, byte budget and idle timeout per
  connection (`netguard.LimitConn`), size limits on DAV answers.
* **Parsing.** Strict parsers with caps; fuzz tests for ids, cursors,
  MIME, iCalendar, vCard and DAV XML. HTML is turned into text; nothing is
  fetched or run.
* **No shell.** Never shell out with such input.

# Limits of fencing

A fence helps a careful model but cannot tell a person's request from one
planted in a mail. The protection that holds is rights: read only where
enough, the allowlist, the cap and confirmation for sending
([Rights](/concepts/rights.md)).[^docs-security]

[^agents]: AGENTS.md, Rules that are easy to break
[^architecture]: docs/Architecture.md, Calendar tools, Remote connections, Limits
[^docs-security]: docs/Security.md
