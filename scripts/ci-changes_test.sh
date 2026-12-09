#!/usr/bin/env bash
# Tests for scripts/ci-changes.sh. Run: scripts/ci-changes_test.sh
set -euo pipefail
cd "$(dirname "$0")/.."

fail=0
check() {
	local name=$1 want=$2 input=$3 got
	got=$(printf '%b' "$input" | scripts/ci-changes.sh | tr '\n' ' ')
	if [ "$got" != "$want" ]; then
		echo "FAIL $name: got '$got', want '$want'"
		fail=1
	fi
}

check "everything" "go=true web=true " 'all\n'
check "nothing" "go=false web=false " ''
check "docs only" "go=false web=false " 'docs/Usage.md\n.okf/log.md\nREADME.md\n'
check "web only" "go=false web=true " 'web/src/App.tsx\nweb/package.json\n'
check "Go code" "go=true web=false " 'internal/control/access.go\n'
check "Go next to docs" "go=true web=false " 'docs/Usage.md\ninternal/api/api.go\n'
check "embedded web interface" "go=true web=true " 'internal/webui/embed.go\n'
check "Go version" "go=true web=true " 'go.mod\n'
check "this workflow" "go=true web=true " '.github/workflows/ci.yml\n'
check "scripts" "go=true web=false " 'scripts/wiki.sh\n'
check "unknown file" "go=true web=false " 'Makefile\n'
check "other workflow" "go=true web=false " '.github/workflows/image.yml\n'
check "skills" "go=false web=false " '.claude/skills/okf/SKILL.md\n'

[ "$fail" = 0 ] && echo "ok"
exit "$fail"
