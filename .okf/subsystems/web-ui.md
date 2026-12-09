---
type: Subsystem
title: Web UI
description: The React app in web/, embedded with the webui build tag, talking to internal/api.
tags: [web, ui, react]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, One process, Web API
  - id: makefile
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/Makefile
    title: Makefile
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md
---

# Shape

`web/` is a React app built with Vite and ui-sdk; texts go through
react-intl (`npm run i18n:check` keeps the English catalog current).
`npm run build` writes to `internal/webui/dist`, and `internal/webui`
embeds it with the build tag `webui` (`make build`). Without the tag the
binary serves no web interface.[^makefile] [^architecture]

# Areas

Setup with the code, sign-in, accounts (autodetect, connection test with
fingerprint confirmation), spaces and their rights, accesses (the key
shown once), waiting messages (send or discard), the OAuth consent page,
activity, users (admins), own settings (language, password).

# Rules

* Changing requests send `X-Ownbridge-Request: 1` with the session cookie.
* UI text describes the effect for the person, never the technology
  ([UI text](/conventions/ui-text.md)); web/AGENTS.md has the rest.[^agents]
* Done means clicked through in a browser, light and dark, desktop and
  375 px.

[^architecture]: docs/Architecture.md, One process, Web API
[^makefile]: Makefile
[^agents]: AGENTS.md
