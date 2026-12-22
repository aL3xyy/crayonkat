#!/usr/bin/env bash
# Run every check CI runs, plus go vet for the other system and the tests without -race.
# A passing step prints one line, a failing one prints its whole output.
#
# When everything passes it writes a "verified" stamp of the working copy (see hooks/lib.sh);
# Claude Code's commit hook won't commit Go or script changes without a matching stamp.
#
# On Windows run it from Git Bash. The race tests need cgo, so a C compiler (e.g. MinGW-w64).
# Without one they are skipped with a warning and CI's -race run is the real check.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1
. scripts/hooks/lib.sh

failed=0
before="$(worktree_tree)"

step() {
	local name="$1" out
	shift
	if out="$("$@" 2>&1)"; then
		echo "ok    $name"
		return
	fi
	failed=1
	printf 'FAIL  %s\n%s\n' "$name" "$out"
}

# gofmt -l only lists the files, it doesn't fail on them.
formatted() {
	local files
	files="$(gofmt -l .)" || return 1
	[ -z "$files" ] || { echo "$files"; return 1; }
}

step "gofmt" formatted
step "go vet (linux)" env GOOS=linux go vet ./...
step "go vet (windows)" env GOOS=windows go vet ./...
# Same version as .github/workflows/ci.yml.
# For both systems: what only Windows uses is unused on Linux, where CI runs it.
# Built first, because go run with another GOOS builds it for that one too.
tools=$(mktemp -d)
trap 'rm -rf "$tools"' EXIT
step "staticcheck (build)" env GOOS= GOBIN="$(cygpath -w "$tools" 2>/dev/null || echo "$tools")" go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
step "staticcheck (linux)" env GOOS=linux "$tools/staticcheck" ./...
step "staticcheck (windows)" env GOOS=windows "$tools/staticcheck" ./...
step "go test" go test ./...
# Go turns cgo off by itself when it finds no C compiler, and -race can't run without cgo.
if [ "$(go env CGO_ENABLED)" = 1 ]; then
	step "go test -race" go test -race ./...
else
	echo "SKIP  go test -race (no C compiler here, CI runs it)"
fi

if [ "$failed" = 0 ]; then
	# A file changed while the checks ran: what passed isn't what's on disk now.
	if [ "$(worktree_tree)" != "$before" ]; then
		echo "FAIL  files changed while the checks ran, run it again"
		exit 1
	fi
	echo "$before" >"$(stamp_dir)/verified"
fi
exit "$failed"
