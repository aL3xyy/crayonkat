#!/usr/bin/env bash
# Claude Code PostToolUse hook for Edit and Write: gofmt the Go file that was just changed.
# If gofmt can't parse it, exit 2 hands its error back to Claude so the broken file is fixed
# right away instead of at the next check.sh.
#
# The hook's JSON comes on stdin. There's no jq on every machine, so grep pulls out the path;
# quotes inside JSON strings are written \", so a "file_path" inside file content can't match.
set -uo pipefail

path="$(grep -o '"file_path"[[:space:]]*:[[:space:]]*"[^"]*"' | head -n 1 | sed 's/.*:[[:space:]]*"//; s/"$//')"
# JSON writes a Windows backslash as two.
path="${path//\\\\/\\}"
case "$path" in
*.go) ;;
*) exit 0 ;;
esac
[ -f "$path" ] || exit 0

if ! out="$(gofmt -w "$path" 2>&1)"; then
	echo "gofmt failed on $path:" >&2
	echo "$out" >&2
	exit 2
fi
