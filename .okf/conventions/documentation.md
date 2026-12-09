---
type: Convention
title: Documentation
description: User docs live in docs/ and change in the same PR as the behaviour; docs/Architecture.md is the binding design; this bundle changes with the rules it describes.
tags: [docs, process, wiki]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: agents
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/AGENTS.md
    title: AGENTS.md, Documentation and Project knowledge
  - id: wiki-sh
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/scripts/wiki.sh
    title: scripts/wiki.sh
---

# Where things are written

* `docs/`: user documentation (Usage, MCP, Providers, Security, Docker,
  Reference) and `docs/Architecture.md`, the binding design. Changed in the
  same PR as the behaviour it describes, together with the README where it
  covers the same.[^agents]
* `.okf/`: this bundle, for maintainers: vocabulary, conventions, reasons.
  A PR that changes a rule, a decision, a stored format or how a subsystem
  works updates the matching concept, its `generated` date and `sources`,
  and adds a dated line to `log.md`.
* `AGENTS.md`: the rules that are easy to break and the commands.

# The wiki

The `wiki` workflow copies `docs/` to the GitHub wiki on every push to
`main` (`scripts/wiki.sh`: `README.md` becomes `Home`, links between pages
lose `.md`, links out of `docs/` point at the repository). Never edit the
wiki itself. Links within `docs/` stay relative so they work in both
places; `scripts/wiki_test.sh` checks the conversion on the real pages.[^wiki-sh]

# Writing

* Plain words, the effect for the person first; technical names in code
  spans.
* Provider settings that were not tried are marked **unverified**.
* Public repository: no names of people, no local paths, no unfixed
  security findings.

[^agents]: AGENTS.md, Documentation and Project knowledge
[^wiki-sh]: scripts/wiki.sh
