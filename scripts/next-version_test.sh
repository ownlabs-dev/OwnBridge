#!/usr/bin/env bash
# Tests for scripts/next-version.sh in a throwaway Git repository.
# Run: scripts/next-version_test.sh
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fails=0

mkdir -p "$work/scripts"
cp "$here/next-version.sh" "$here/commit-type.sh" "$work/scripts/"
cd "$work" || exit 1
git init -q -b main
git config user.email test@example.com
git config user.name test
git config commit.gpgsign false
git config tag.gpgsign false

commit() { git commit -q --allow-empty -m "$1" ${2:+-m "$2"}; }

# expect <want version> <want previous> <want bump>
expect() {
  local got
  got=$(scripts/next-version.sh "$work/notes.md" 2>/dev/null | tr '\n' ' ')
  local want="version=$1 previous=$2 bump=$3 "
  if [ "$got" = "$want" ]; then
    echo "ok    $want"
  else
    echo "FAIL  got '$got', want '$want'"
    fails=$((fails + 1))
  fi
}

# notes_has <text>
notes_has() {
  if grep -qF -- "$1" "$work/notes.md"; then
    echo "ok    notes contain '$1'"
  else
    echo "FAIL  notes miss '$1':"
    cat "$work/notes.md"
    fails=$((fails + 1))
  fi
}

commit "chore: start"
expect "" "" none
commit "docs: readme"
expect "" "" none
# No tag yet: whatever would release something makes the first release 0.1.0.
commit "fix: first fix"
expect 0.1.0 "" patch
commit "feat: something new"
expect 0.1.0 "" minor
notes_has "## New"
notes_has "- feat: something new"
notes_has "- fix: first fix"
commit "feat!: breaking before the first release"
expect 0.1.0 "" major
notes_has "## Breaking changes"
git tag v0.1.0

expect "" 0.1.0 none
commit "Add stuff without a type"
expect "" 0.1.0 none
commit "fix(web): a label"
expect 0.1.1 0.1.0 patch
commit "perf: faster"
expect 0.1.1 0.1.0 patch
commit "feat(api): new route"
expect 0.2.0 0.1.0 minor
git tag v0.2.0
commit "fix: after 0.2.0"
# Pre-release tags are not releases.
git tag v0.3.0-rc.1
expect 0.2.1 0.2.0 patch
# In 0.x a breaking change raises the minor number, not the major one.
commit "refactor: move" "BREAKING CHANGE: the flag -x is gone"
expect 0.3.0 0.2.0 major
notes_has "## Breaking changes"
notes_has "- refactor: move"
commit "feat!: new format"
expect 0.3.0 0.2.0 major
git tag v0.3.0

# From 1.0.0 on (made on purpose), a breaking change raises the major number.
commit "feat: ready for 1.0"
git tag v1.0.0
commit "fix: after 1.0.0"
expect 1.0.1 1.0.0 patch
commit "feat: new after 1.0.0"
expect 1.1.0 1.0.0 minor
commit "feat!: break after 1.0.0"
expect 2.0.0 1.0.0 major
git tag v2.0.0

# Merge commits are skipped; the commits they bring in count.
git checkout -q -b side
commit "fix: on a branch"
git checkout -q main
git merge -q --no-ff side -m "Merge pull request #1 from someone/side"
expect 2.0.1 2.0.0 patch

if [ "$fails" = 0 ]; then echo "all passed"; else echo "$fails failed"; exit 1; fi
