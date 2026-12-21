#!/usr/bin/env bash
# Prints the release notes of <version>: the `## [<version>] - date` section of CHANGELOG.md, without its heading line.
set -euo pipefail

version="${1:?usage: release-notes.sh <version>}"
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

notes=$(awk -v v="$version" '
  index($0, "## [" v "]") == 1 { on = 1; next }
  on && /^## \[/ { exit }
  on { print }
' "$root/CHANGELOG.md")
if [ -z "$(printf '%s' "$notes" | tr -d '[:space:]')" ]; then
  echo "CHANGELOG.md has no notes for $version" >&2
  exit 1
fi
printf '%s\n' "$notes" | sed -e :a -e '/^\n*$/{$d;N;ba' -e '}' | sed '1{/^$/d}'
