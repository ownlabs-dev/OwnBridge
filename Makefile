.PHONY: web build test

# Node comes from nvm on the maintainer's machine, so load it first.
web:
	@bash -c 'export NVM_DIR="$$HOME/.nvm"; [ -s "$$NVM_DIR/nvm.sh" ] && . "$$NVM_DIR/nvm.sh"; cd web && { [ -d node_modules ] || npm ci; } && npm run build'

# The binary with the web interface built in. VERSION is what
# "ownbridge version" shows; releases are built as X.Y.Z by
# .github/workflows/release.yml, anything else counts as a development
# build.
VERSION ?= dev
build: web
	go build -tags webui -ldflags "-X main.version=$(VERSION)" -o bin/ownbridge ./cmd/ownbridge

test:
	go vet ./... && go test ./...
