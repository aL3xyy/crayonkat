#!/usr/bin/env bash
# Run every check CI runs, plus go vet for the other system and the tests without -race.
# A passing step prints one line, a failing one prints its whole output.
#
# On Windows run it from Git Bash. The race tests need cgo, so a C compiler (e.g. MinGW-w64).
# Without one they are skipped with a warning and CI's -race run is the real check.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

failed=0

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
# Go can show an old result here: it doesn't see what go list reads.
step "licenses" go test -count=1 ./cmd/makenotices
# Go turns cgo off by itself when it finds no C compiler, and -race can't run without cgo.
if [ "$(go env CGO_ENABLED)" = 1 ]; then
	step "go test -race" go test -race ./...
else
	echo "SKIP  go test -race (no C compiler here, CI runs it)"
fi
# The pages in a real browser. Only on Windows, like the Connection page, and
# only once the tools are there: see e2e/README.md.
if [ "$(go env GOOS)" != windows ]; then
	echo "SKIP  browser tests (Windows only so far, CI runs them)"
elif [ ! -d e2e/node_modules ]; then
	echo "SKIP  browser tests (not set up here, see e2e/README.md; CI runs them)"
else
	step "browser tests" bash -c "cd e2e && npx playwright test --reporter=line"
fi

exit "$failed"
