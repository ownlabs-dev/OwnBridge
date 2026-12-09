#!/usr/bin/env bash
# Builds the GitHub wiki from docs/, so the documentation keeps being edited
# and reviewed with the code and the wiki is only a copy (.github/workflows/wiki.yml).
#
#   scripts/wiki.sh <out-dir> [<repository>] [<branch>]
#
# docs/README.md becomes Home.md, every other page keeps its name. Links
# between pages lose ".md" (the wiki's page names), links out of docs/
# ("../deploy/...") point at the file in the repository, and images/ is
# copied as it is. _Sidebar.md is the list of pages in docs/README.md,
# _Footer.md says where to edit. <out-dir> is emptied first (except .git).
set -euo pipefail

out=${1:?usage: scripts/wiki.sh <out-dir> [<repository>] [<branch>]}
mkdir -p "$out"
out=$(cd "$out" && pwd)
cd "$(dirname "$0")/.."
repo=${2:-ownlabs-dev/ownbridge}
branch=${3:-main}
blob="https://github.com/${repo}/blob/${branch}"
tree="https://github.com/${repo}/tree/${branch}"

find "$out" -mindepth 1 -maxdepth 1 ! -name .git -exec rm -rf {} +

# convert rewrites the link targets of one page; markdown links "](x)" and
# the HTML attributes href/src.
convert() {
  BLOB="$blob" TREE="$tree" perl -pe '
    sub target {
      my ($t) = @_;
      return $t if $t =~ m{^([a-z][a-z0-9+.-]*:|#|/)}i;  # absolute or same page
      my ($path, $frag) = $t =~ /^([^#]*)(#.*)?$/;
      $frag //= "";
      if ($path =~ s{^\.\./}{}) {                        # out of docs/
        $path = "" if $path eq "README.md";
        return ($path eq "" || $path =~ m{/$} ? "$ENV{TREE}/" : "$ENV{BLOB}/") . $path . $frag;
      }
      return "Home$frag" if $path eq "README.md";
      return "$1$frag" if $path =~ m{^([^/]+)\.md$};     # another page
      return "$ENV{TREE}/docs/$path$frag" if $path =~ m{/$}; # a folder
      return $t;                                         # images/x.png
    }
    s{\]\(([^)\s]+)\)}{"](" . target($1) . ")"}ge;
    s{\b(href|src)="([^"]+)"}{"$1=\"" . target($2) . "\""}ge;
    # "[Updates.md](Updates)" reads "[Updates](Updates)" in the wiki.
    s{\[(`?)([^\]`/]+)\.md\1\]\(\2(#[^)]*)?\)}{[$1$2$1]($2$3)}g;
  ' "$1"
}

for f in docs/*.md; do
  name=$(basename "$f")
  [ "$name" = README.md ] && name=Home.md
  convert "$f" >"$out/$name"
done
[ -d docs/images ] && cp -R docs/images "$out/images"

# The sidebar: headings and the links to pages (and to files such as
# CONTRIBUTING.md) of docs/README.md, without the descriptions.
sidebar=$(mktemp)
trap 'rm -f "$sidebar"' EXIT
{
  echo "**[Home](README.md)**"
  perl -ne '
    if (/^## (.+)/) { print "\n**$1**\n\n"; next }
    print "- [$2]($1$2.md)\n" if m{^- \[[^]]*\]\(((?:\.\./)?)([^)/#]+)\.md\)};
  ' docs/README.md
} >"$sidebar"
convert "$sidebar" >"$out/_Sidebar.md"

cat >"$out/_Footer.md" <<EOF
This wiki is copied from [\`docs/\`](${tree}/docs) in the repository; changes go there, in a pull request.
EOF
