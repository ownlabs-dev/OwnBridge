---
type: Decision
title: No third-party lookup of mail settings
description: Autodetect uses a built-in provider list, the domain's DNS SRV records and autoconfig.<domain>, never a third party's database such as Mozilla's ISPDB.
tags: [decision, autodetect, privacy]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: architecture
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Packages
  - id: rfc6186
    resource: https://www.rfc-editor.org/rfc/rfc6186
    title: "RFC 6186: Use of SRV Records for Locating Email Submission/Access Services"
  - id: docs-providers
    resource: https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Providers.md
    title: docs/Providers.md
---

# Decision

`internal/autodetect` finds settings for an address from, in this order:
a provider list built into OwnBridge, the domain's DNS SRV records (RFC
6186, RFC 6764 for DAV), and `https://autoconfig.<domain>/`. It never asks
a third party (Mozilla's ISPDB, a provider's central autodiscover, a
search engine).[^architecture] [^rfc6186]

# Why

* Asking a third party tells it which addresses this server's users
  connect; self-hosting is chosen to avoid exactly that.
* The domain's own DNS and its own autoconfig host are the domain owner's
  statements; a central database is someone else's guess.
* The built-in list covers the common providers and is reviewed in the
  repository with their notes ([Providers](https://github.com/ownlabs-dev/ownbridge/blob/main/docs/Providers.md)).[^docs-providers]

# Consequences

Less common providers without SRV records or autoconfig need settings
entered by hand; contributions to the built-in list are welcome.

[^architecture]: docs/Architecture.md, Packages
[^rfc6186]: "RFC 6186: Use of SRV Records for Locating Email Submission/Access Services"
[^docs-providers]: docs/Providers.md
