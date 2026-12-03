#!/bin/bash

# release-notes.sh
# Prints the GitHub release notes for a tag: the README section
# "## ✨ What's New in v<version>", then install and full-diff lines.
# Fails if the README has no section for that version, so a release
# cannot go out without notes.
#
# Usage: scripts/release-notes.sh v0.17.2 > notes.md
#        goreleaser release --clean --release-notes notes.md

set -euo pipefail

tag="${1:?usage: $0 <tag, e.g. v0.17.2>}"
root="$(cd "$(dirname "$0")/.." && pwd)"
readme="$root/README.md"
heading="## ✨ What's New in $tag"

# Lines after the heading up to the next "## " heading or "---" rule,
# without leading or trailing blank lines.
section="$(awk -v h="$heading" '
	$0 == h          { found = 1; next }
	found && (/^## / || /^---/) { exit }
	found            { print }
' "$readme" | sed -e '/./,$!d' | sed -e ':a' -e '/^\n*$/{$d;N;ba' -e '}')"

if [ -z "$section" ]; then
	echo "release-notes: no \"$heading\" section in README.md" >&2
	exit 1
fi

go_version="$(awk '$1 == "go" { print $2; exit }' "$root/go.mod")"
go_version="${go_version%.0}"

printf '%s\n\n' "$section"
printf '**Install / upgrade:** `atrack update`, `brew upgrade atrack`, `scoop update atrack`, or download an archive below. Building from source needs Go %s.\n' "$go_version"

if prev="$(git -C "$root" describe --tags --abbrev=0 "$tag^" 2>/dev/null)"; then
	printf '\n**Full diff:** https://github.com/alfaXphoori/AgentTrack/compare/%s...%s\n' "$prev" "$tag"
fi
