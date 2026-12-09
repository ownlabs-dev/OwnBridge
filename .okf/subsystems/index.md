# Subsystems

* [Control plane](control-plane.md) - internal/control: every operation and permission check, the Actor and control.Access, users, the activity log.
* [Store on ablage](store-ablage.md) - internal/store keeps ownbridge.db as typed ablage repositories with string ids, no joins and additive-only schema changes.
* [Remote layer](remote-layer.md) - netguard, remote, imap, smtp, dav and autodetect: how OwnBridge reaches mail, calendar and contact servers safely.
* [JMAP mail driver](jmap-driver.md) - internal/mail/jmapdriver: the second mail.Backend, over JMAP, with the same tools and outputs as the IMAP driver.
* [MCP endpoints](mcp-endpoints.md) - internal/mcpd serves one MCP endpoint per space plus /mcp, authenticates, applies limits, offers only allowed tools and fences content.
* [OAuth for MCP programs](oauth.md) - internal/oauth with sesam's oauthserver: discovery per space address, dynamic registration, PKCE, consent with narrowing, tokens bound to one space.
* [Web UI](web-ui.md) - The React app in web/, embedded with the webui build tag, talking to internal/api.
