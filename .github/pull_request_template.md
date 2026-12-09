<!-- Title: Conventional Commits, e.g. "feat(calendar): expand recurring events". Every commit on main must follow it too. -->

Closes #

## What changes

## How it was tested end to end

<!-- What you did, as a person using OwnBridge would: which flow, against which server (a local OwnMail, a real provider, …), with which AI program. Unit tests alone are not "end to end". -->

- [ ] `gofmt`, `go vet ./...` and `go test -race ./...` (if Go changed)
- [ ] `npm run lint`, `npm test -- --run`, `npm run i18n:check`, `npm run build` in `web/` (if the web app changed)
- [ ] Tried in the running program: `make build` and `bin/ownbridge serve`, or the container (web interface in light and dark, desktop and 375 px; MCP tools from a real client)
- [ ] No password, token or mail content shows up in logs, activity, API answers or tool errors
- [ ] Docs in `docs/`, README and `.okf` updated where they describe this (`okf_validate.py .okf --strict`)

## Not tested / open questions

<!-- Say explicitly what you could not test and why. -->
