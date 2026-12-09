# Decisions

* [Spaces with their own addresses](spaces-with-own-addresses.md) - Programs connect to a space with its own MCP address instead of one endpoint for all accounts, because OAuth tokens bind to an address and a person wants different reach for different programs.
* [Rights on the space, accesses only narrow](rights-on-space-accesses-narrow.md) - Rights live on the space's account rows; an access (key or OAuth) can only switch to read only or no sending, so a program's reach is read in one place.
* [No local search index in version 1](no-local-search-index-v1.md) - OwnBridge keeps no copy of mail; searches run on the mail server with time and byte budgets and continue with a cursor.
* [Certificate pinning, never skip verification](certificate-pinning-not-skip-verify.md) - Self-signed certificates are accepted only by pinning the SHA-256 fingerprint the person confirmed; there is no switch to turn verification off.
* [Private addresses only with a flag](private-hosts-flag.md) - Connections to non-public addresses are refused unless the operator starts OwnBridge with -allow-private-hosts; names are resolved once and the checked address is dialled.
* [go-webdav for CalDAV and CardDAV](go-webdav-for-dav.md) - The DAV clients use emersion/go-webdav with OwnBridge's transport and limits instead of a client written from scratch.
* [Copy code from OwnMail, no shared module](copy-from-ownmail-not-shared-module.md) - Code taken from OwnMail is copied with a provenance comment instead of being moved into a shared module, keeping both projects free to change.
* [Dynamic OAuth resources in sesam](sesam-dynamic-oauth-resources.md) - Every space is its own OAuth protected resource, so sesam's oauthserver had to accept resources computed per request instead of one fixed audience.
* [Several users on one server](multi-user.md) - One installation serves several people with strictly separated data; the first user is admin, admins invite others and can set per-user limits.
* [No third-party lookup of mail settings](no-third-party-autoconfig-lookup.md) - Autodetect uses a built-in provider list, the domain's DNS SRV records and autoconfig.<domain>, never a third party's database such as Mozilla's ISPDB.
* [Own JMAP client on encoding/json](own-jmap-client.md) - internal/remote/jmap is a small client on the standard library instead of a JMAP library, so OwnBridge's checks sit between every request and its answer.
