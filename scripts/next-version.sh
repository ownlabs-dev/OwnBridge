#!/usr/bin/env bash
# Computes the next release version from the Conventional Commits since the
# last release tag vX.Y.Z and writes the release notes. Used by
# .github/workflows/release.yml; tested by scripts/next-version_test.sh.
#
#   scripts/next-version.sh [<notes-file>]
#
# Prints three lines on stdout:
#   version=<X.Y.Z or empty when there is nothing to release>
#   previous=<X.Y.Z of the last release, empty before the first>
#   bump=<major|minor|patch|none>  (the highest level of the commits)
# and, with <notes-file>, writes the release notes (markdown) there.
#
# Rules (scripts/commit-type.sh decides per commit): a breaking change
# ("!" or a "BREAKING CHANGE:" footer) raises the major number, feat: the
# minor number, fix: and perf: the patch number; the highest wins. Other
# types release nothing. The first release (no tag vX.Y.Z yet) is 0.1.0
# when anything since the start of the history would release something.
# Before 1.0.0 (0.x), a breaking change raises only the minor number
# (0.4.2 -> 0.5.0), as semver allows for 0.x; leaving 0.x for 1.0.0 is a
# deliberate decision and needs a change to this script, never a tag made
# by hand.
#
# Merge commits are skipped: their changes are in the commits they bring
# in. Commits that do not follow the format count as "none" (the commits
# check of CI keeps them out of main) and are listed on stderr.
#
# RELEASE_REF (default HEAD) is the commit to release.
set -euo pipefail
cd "$(dirname "$0")/.."

ref=${RELEASE_REF:-HEAD}
notes=${1:-}

# The newest tag vX.Y.Z (no pre-releases) reachable from ref.
previous_tag=$(git tag --merged "$ref" --list 'v[0-9]*.[0-9]*.[0-9]*' --sort=-v:refname |
  grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -n 1 || true)
if [ -n "$previous_tag" ]; then
  range="$previous_tag..$ref"
  previous=${previous_tag#v}
else
  range=$ref
  previous=
fi

bump=none
rank() { case $1 in major) echo 3 ;; minor) echo 2 ;; patch) echo 1 ;; *) echo 0 ;; esac; }
breaking=() features=() fixes=()

# One record per commit: hash, subject, body, separated by \x1f, ended by \x1e.
while IFS= read -r -d $'\x1e' record; do
  record=${record#$'\n'}
  [ -n "$record" ] || continue
  hash=${record%%$'\x1f'*}
  rest=${record#*$'\x1f'}
  subject=${rest%%$'\x1f'*}
  body=${rest#*$'\x1f'}
  if ! kind=$(scripts/commit-type.sh "$subject" "$body" 2>/dev/null); then
    echo "not a Conventional Commit, ignored: ${hash::7} $subject" >&2
    continue
  fi
  line="- ${subject} (${hash::7})"
  case $kind in
    major) breaking+=("$line") ;;
    minor) features+=("$line") ;;
    patch) fixes+=("$line") ;;
  esac
  if [ "$(rank "$kind")" -gt "$(rank "$bump")" ]; then
    bump=$kind
  fi
done < <(git log --no-merges --format='%H%x1f%s%x1f%b%x1e' "$range")

version=
if [ "$bump" != none ]; then
  if [ -z "$previous" ]; then
    version=0.1.0
  else
    IFS=. read -r major minor patch <<<"$previous"
    effective=$bump
    if [ "$major" = 0 ] && [ "$bump" = major ]; then
      effective=minor
    fi
    case $effective in
      major) version="$((major + 1)).0.0" ;;
      minor) version="$major.$((minor + 1)).0" ;;
      patch) version="$major.$minor.$((patch + 1))" ;;
    esac
  fi
fi

echo "version=$version"
echo "previous=$previous"
echo "bump=$bump"

if [ -n "$notes" ]; then
  {
    section() { # title lines...
      local title=$1
      shift
      [ $# -gt 0 ] || return 0
      printf '## %s\n\n' "$title"
      printf '%s\n' "$@"
      printf '\n'
    }
    section "Breaking changes" ${breaking[@]+"${breaking[@]}"}
    section "New" ${features[@]+"${features[@]}"}
    section "Fixes" ${fixes[@]+"${fixes[@]}"}
  } >"$notes"
fi
