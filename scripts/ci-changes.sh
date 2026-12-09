#!/usr/bin/env bash
# Tells ci.yml which checks a change needs. Reads changed paths (one per
# line) on stdin and prints
#   go=true|false   the Go checks (vet, tests, vulnerabilities)
#   web=true|false  the web interface (lint, tests, texts, build)
# Without a list (push to main, by hand) everything runs: ci.yml passes
# "all". Run: git diff --name-only A B | scripts/ci-changes.sh
#
# The Go checks skip only changes that cannot reach Go code: docs, the
# knowledge bundle, the web interface's sources and Markdown. Anything
# else, including files nobody thought of yet, runs them. The web checks
# run for the web interface, the Go code that embeds it, and the Go
# version.
set -euo pipefail

go=false
web=false
while IFS= read -r path; do
	[ -n "$path" ] || continue
	if [ "$path" = all ]; then
		go=true
		web=true
		continue
	fi
	case "$path" in
	docs/* | .okf/* | web/* | .claude/* | *.md | .github/ISSUE_TEMPLATE/* | .github/dependabot.yml) ;;
	*) go=true ;;
	esac
	case "$path" in
	web/* | internal/webui/* | go.mod | go.sum | .github/workflows/ci.yml | scripts/ci-changes.sh) web=true ;;
	esac
done
echo "go=$go"
echo "web=$web"
