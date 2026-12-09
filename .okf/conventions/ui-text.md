---
type: Convention
title: UI text
description: UI text describes the effect for the person, never the technology; light and dark, desktop and 375 px.
tags: [ui, text, web]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, UI text
---

# Rule

Labels, titles, messages and help texts say what something does for the
person, never which technology or library is behind it. No protocol or
library names as labels, not even in brackets.[^agents]

| Instead of | Write |
|------------|-------|
| "IMAP/SMTP test" | "Check the connection" |
| "Pin certificate (SHA-256)" | "Trust this certificate" with the fingerprint shown to compare |
| "OAuth client" | "Connected program" |
| "Bearer token" | "Access key" |
| "RRULE" | "Repeats" |

Technical names belong in code comments, `docs/Reference.md`,
`docs/MCP.md` and this bundle.

# Checking

UI changes are clicked through in a browser in light and dark, on a
desktop width and at 375 px.

[^agents]: AGENTS.md, UI text
