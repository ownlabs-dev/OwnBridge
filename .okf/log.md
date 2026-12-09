# Update Log

## 2026-12-09
* **New**: per-user limits set by admins, `GET /healthz`, a replaceable master key source; secrets are sealed in two levels, a data key per user (`"ownbridge user key\x00" + userID`) under the master key — [Secrets](/concepts/secrets.md).
* **New**: the bundle — overview, architecture (components, request flow), concepts (accounts, spaces, accesses, rights, secrets, message ids, untrusted content), subsystems (control plane, store, remote layer, MCP endpoints, OAuth, web UI), conventions (documentation, git and pull requests, security patterns, testing, UI text) and the first decisions, written from `docs/Architecture.md` and `AGENTS.md` while the repository was set up.
