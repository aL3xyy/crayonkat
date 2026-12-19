#!/usr/bin/env bash
# Writes everything the reviewer needs into one file, so it starts from the change itself
# instead of from our chat. Prints the file's path.
#
#   scripts/review-package.sh "what the feature does and why" [design note or file to read]...
#
# The diff covers new files too. It also writes the "reviewed" stamp that the commit hook
# looks for: it proves a package was made for this commit, the reviewer's findings are on us.
set -euo pipefail
cd "$(dirname "$0")/.." || exit 1
. scripts/hooks/lib.sh

[ $# -ge 1 ] && [ -n "$1" ] || { echo "usage: $0 \"feature description\" [file to read]..." >&2; exit 2; }
about="$1"
shift

dir="$(stamp_dir)"
out="$dir/review.md"
tree="$(worktree_tree)"
files="$(git diff --name-only HEAD "$tree")"
[ -n "$files" ] || { echo "nothing changed since HEAD" >&2; exit 1; }

{
	echo "# Review package"
	echo
	echo "## What this change does"
	echo
	echo "$about"
	echo
	echo "## Project rules"
	echo
	echo "- Go stdlib first, SQLite with hand-written SQL, context passed everywhere, graceful shutdown."
	echo "- Runs on Linux, Windows and macOS. Release builds have CGO_ENABLED=0."
	echo "- gofmt, go vet (linux + windows), staticcheck and the tests already passed. Don't repeat what they catch."
	if [ $# -gt 0 ]; then
		echo
		echo "## Read these first"
		echo
		for f in "$@"; do echo "- $f"; done
	fi
	echo
	echo "## Changed files"
	echo
	echo "$files" | sed 's/^/- /'
	echo
	echo "## Diff against HEAD ($(git rev-parse --short HEAD))"
	echo
	echo '```diff'
	git diff HEAD "$tree"
	echo '```'
} >"$out"

git rev-parse HEAD >"$dir/reviewed"
echo "$out"
